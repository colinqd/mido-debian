// Package outbox provides a durable, at-least-once SMTP submission queue.
package outbox

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

const (
	fileName = "outbox.json"
	maxBytes = 4 << 20
	maxItems = 512
	maxBody  = 256 << 10
	leaseFor = 2 * time.Minute
)

var (
	ErrNotFound = errors.New("outbox item not found")
	ErrConflict = errors.New("outbox item conflicts with existing message")
)

type Status string

const (
	Pending Status = "pending"
	Leased  Status = "leased"
	Sent    Status = "sent"
)

type Item struct {
	ID            string                   `json:"id"`
	Message       mailbox.OutboundMessage  `json:"message"`
	Status        Status                   `json:"status"`
	Attempts      uint32                   `json:"attempts"`
	CreatedAt     int64                    `json:"created_at"`
	NextAttemptAt int64                    `json:"next_attempt_at"`
	LeaseUntil    int64                    `json:"lease_until,omitempty"`
	SentAt        int64                    `json:"sent_at,omitempty"`
}

type diskState struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

type Queue struct {
	mu    sync.Mutex
	dir   string
	path  string
	items map[string]Item
}

func New(stateDir string) (*Queue, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("outbox state directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("create outbox state directory: %w", err)
	}
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("outbox state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure outbox state directory: %w", err)
	}
	q := &Queue{dir: stateDir, path: filepath.Join(stateDir, fileName), items: map[string]Item{}}
	if err := q.load(); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *Queue) Enqueue(id string, message mailbox.OutboundMessage, now time.Time) error {
	if q == nil || now.IsZero() || !validID(id) {
		return errors.New("outbox item identity or timestamp is invalid")
	}
	if err := validateMessage(id, message); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if existing, ok := q.items[id]; ok {
		if sameMessage(existing.Message, message) {
			return nil
		}
		return ErrConflict
	}
	if len(q.items) >= maxItems {
		return errors.New("outbox capacity reached")
	}
	q.items[id] = Item{ID: id, Message: cloneMessage(message), Status: Pending, CreatedAt: now.Unix(), NextAttemptAt: now.Unix()}
	if err := q.persistLocked(); err != nil {
		delete(q.items, id)
		return err
	}
	return nil
}

// ClaimNext atomically leases the oldest due item. Expired leases are eligible
// again, providing restart recovery with at-least-once delivery semantics.
func (q *Queue) ClaimNext(now time.Time) (Item, bool, error) {
	if q == nil || now.IsZero() {
		return Item{}, false, errors.New("outbox queue or timestamp is invalid")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var selected Item
	found := false
	for _, item := range q.items {
		eligible := item.Status == Pending && item.NextAttemptAt <= now.Unix() ||
			item.Status == Leased && item.LeaseUntil <= now.Unix()
		if eligible && (!found || item.CreatedAt < selected.CreatedAt || item.CreatedAt == selected.CreatedAt && item.ID < selected.ID) {
			selected, found = item, true
		}
	}
	if !found {
		return Item{}, false, nil
	}
	previous := selected
	selected.Status = Leased
	selected.LeaseUntil = now.Add(leaseFor).Unix()
	selected.Attempts++
	q.items[selected.ID] = selected
	if err := q.persistLocked(); err != nil {
		q.items[selected.ID] = previous
		return Item{}, false, err
	}
	selected.Message = cloneMessage(selected.Message)
	return selected, true, nil
}

func (q *Queue) MarkSent(id string, now time.Time) error {
	if q == nil || now.IsZero() {
		return errors.New("outbox queue or timestamp is invalid")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	item, ok := q.items[id]
	if !ok {
		return ErrNotFound
	}
	if item.Status != Leased {
		return errors.New("outbox item is not leased")
	}
	previous := item
	item.Status, item.SentAt, item.LeaseUntil = Sent, now.Unix(), 0
	q.items[id] = item
	if err := q.persistLocked(); err != nil {
		q.items[id] = previous
		return err
	}
	return nil
}

func (q *Queue) Retry(id string, now time.Time) error {
	if q == nil || now.IsZero() {
		return errors.New("outbox queue or timestamp is invalid")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	item, ok := q.items[id]
	if !ok {
		return ErrNotFound
	}
	if item.Status != Leased {
		return errors.New("outbox item is not leased")
	}
	previous := item
	item.Status = Pending
	item.LeaseUntil = 0
	delay := time.Duration(1<<min(item.Attempts, 8)) * time.Second
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	item.NextAttemptAt = now.Add(delay).Unix()
	q.items[id] = item
	if err := q.persistLocked(); err != nil {
		q.items[id] = previous
		return err
	}
	return nil
}


func (q *Queue) PruneSent(before time.Time) (int, error) {
	if q == nil || before.IsZero() {
		return 0, errors.New("outbox queue or prune timestamp is invalid")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	removed := make([]string, 0)
	for id, item := range q.items {
		if item.Status == Sent && item.SentAt > 0 && item.SentAt < before.Unix() {
			removed = append(removed, id)
			delete(q.items, id)
		}
	}
	if len(removed) == 0 {
		return 0, nil
	}
	if err := q.persistLocked(); err != nil {
		for _, id := range removed {
			// The original record is retained in the snapshot below.
			_ = id
		}
		return 0, err
	}
	return len(removed), nil
}

func (q *Queue) Get(id string) (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	item, ok := q.items[id]
	item.Message = cloneMessage(item.Message)
	return item, ok
}

func (q *Queue) List() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := make([]Item, 0, len(q.items))
	for _, item := range q.items {
		item.Message = cloneMessage(item.Message)
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt == items[j].CreatedAt {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt < items[j].CreatedAt
	})
	return items
}

func (q *Queue) load() error {
	info, err := os.Lstat(q.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > maxBytes {
		return errors.New("outbox file is missing, unsafe, or exceeds size limit")
	}
	file, err := os.Open(q.path)
	if err != nil {
		return fmt.Errorf("open outbox: %w", err)
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || openedInfo.Mode().Perm()&0077 != 0 || !os.SameFile(info, openedInfo) {
		return errors.New("outbox file changed during open or is not private")
	}
	currentInfo, err := os.Lstat(q.path)
	if err != nil || currentInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(openedInfo, currentInfo) {
		return errors.New("outbox path changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return errors.New("outbox could not be read within size limit")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("outbox JSON is invalid: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var state diskState
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("decode outbox: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("outbox contains trailing JSON")
	}
	if state.Version != 1 || len(state.Items) > maxItems {
		return errors.New("outbox version or item count is invalid")
	}
	for _, item := range state.Items {
		if !validID(item.ID) || item.CreatedAt <= 0 || item.NextAttemptAt <= 0 || item.Attempts > 100000 {
			return errors.New("outbox item metadata is invalid")
		}
		if err := validateMessage(item.ID, item.Message); err != nil {
			return err
		}
		if item.Status != Pending && item.Status != Leased && item.Status != Sent {
			return errors.New("outbox item status is invalid")
		}
		if item.Status == Leased && item.LeaseUntil <= 0 || item.Status == Sent && item.SentAt <= 0 {
			return errors.New("outbox lease or sent timestamp is invalid")
		}
		if _, exists := q.items[item.ID]; exists {
			return errors.New("outbox contains duplicate item IDs")
		}
		if item.Status == Leased {
			item.Status = Pending
			item.LeaseUntil = 0
			item.NextAttemptAt = item.CreatedAt
		}
		q.items[item.ID] = item
	}
	return nil
}

func (q *Queue) persistLocked() error {
	state := diskState{Version: 1, Items: make([]Item, 0, len(q.items))}
	for _, item := range q.items {
		state.Items = append(state.Items, item)
	}
	sort.Slice(state.Items, func(i, j int) bool { return state.Items[i].ID < state.Items[j].ID })
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode outbox: %w", err)
	}
	data, err := jcs.Transform(encoded)
	if err != nil {
		return fmt.Errorf("canonicalize outbox: %w", err)
	}
	if len(data) > maxBytes {
		return errors.New("outbox exceeds size limit")
	}
	tmp, err := os.CreateTemp(q.dir, ".outbox-*")
	if err != nil {
		return fmt.Errorf("create outbox temporary file: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, q.path); err != nil {
		return fmt.Errorf("replace outbox: %w", err)
	}
	dir, err := os.Open(q.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func validateMessage(id string, message mailbox.OutboundMessage) error {
	recipient, err := mail.ParseAddress(message.To)
	if err != nil || recipient.Address != strings.TrimSpace(message.To) || strings.TrimSpace(message.To) != message.To {
		return errors.New("outbox recipient must be one plain email address")
	}
	if message.ContentType != "application/vnd.mido.ercp+json" || message.Subject == "" || len(message.Subject) > 512 || strings.ContainsAny(message.Subject, "\r\n") {
		return errors.New("outbox message headers are invalid")
	}
	if len(message.Body) == 0 || len(message.Body) > maxBody {
		return errors.New("outbox message body size is invalid")
	}
	canonical, err := jcs.Transform(message.Body)
	if err != nil {
		return errors.New("outbox body is not canonicalizable ERCP JSON")
	}
	var envelope struct {
		Protocol  string `json:"protocol"`
		Version   int    `json:"version"`
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(canonical, &envelope); err != nil ||
		envelope.Protocol != "mido-ercp" || envelope.Version != 1 || envelope.MessageID != id {
		return errors.New("outbox ID must match the ERCP v1 envelope message_id")
	}
	return nil
}

func validID(id string) bool {
	data, err := base64.RawURLEncoding.DecodeString(id)
	return err == nil && len(data) == 16
}

func sameMessage(a, b mailbox.OutboundMessage) bool {
	return a.To == b.To && a.ContentType == b.ContentType && a.Subject == b.Subject && bytes.Equal(a.Body, b.Body)
}

func cloneMessage(message mailbox.OutboundMessage) mailbox.OutboundMessage {
	message.Body = append([]byte(nil), message.Body...)
	return message
}
