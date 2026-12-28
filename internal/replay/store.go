package replay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gowebpki/jcs"
)

const (
	storeVersion  = 1
	fileName      = "replay-cache.json"
	maxFileBytes  = 4 << 20
	maxEntries    = 50000
	maxMessageAge = 24 * time.Hour
	maxClockSkew  = 5 * time.Minute
)

const (
	StatePending   = "pending"
	StateCompleted = "completed"
)

var (
	ErrAlreadyProcessing = errors.New("ERCP message is already being processed")
	ErrReplayDetected    = errors.New("ERCP message ID has already been completed")
	ErrReplayCapacity    = errors.New("ERCP replay cache is full")
)

type Record struct {
	SenderDeviceID string `json:"sender_device_id"`
	MessageID      string `json:"message_id"`
	ExpiresAt      int64  `json:"expires_at"`
	FirstSeenAt    int64  `json:"first_seen_at"`
	State          string `json:"state"`
}

type diskStore struct {
	Version int      `json:"version"`
	Records []Record `json:"records"`
}

type Store struct {
	mu       sync.Mutex
	dir      string
	path     string
	records  map[string]Record
	inFlight map[string]struct{}
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("replay state directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("create replay state directory: %w", err)
	}
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("replay state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure replay state directory: %w", err)
	}
	store := &Store{
		dir:      stateDir,
		path:     filepath.Join(stateDir, fileName),
		records:  make(map[string]Record),
		inFlight: make(map[string]struct{}),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// Begin reserves a message durably before invoking a processor. Incomplete
// reservations can be retried after a failure or process restart.
func (s *Store) Begin(senderDeviceID, messageID string, expiresAt, now time.Time) (bool, error) {
	if !validDeviceID(senderDeviceID) {
		return false, errors.New("sender DeviceID is invalid")
	}
	if !validMessageID(messageID) {
		return false, errors.New("ERCP message ID must be 128-bit base64url")
	}
	if now.IsZero() || expiresAt.IsZero() || !expiresAt.After(now) ||
		expiresAt.After(now.Add(maxMessageAge+maxClockSkew)) {
		return false, errors.New("ERCP replay expiry is outside the permitted window")
	}
	key := replayKey(senderDeviceID, messageID)
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := cloneRecords(s.records)
	for existingKey, record := range s.records {
		if record.ExpiresAt <= now.Unix() {
			delete(s.records, existingKey)
			delete(s.inFlight, existingKey)
		}
	}
	record, exists := s.records[key]
	if exists && record.State == StateCompleted {
		if len(previous) != len(s.records) {
			if err := s.persistLocked(); err != nil {
				s.records = previous
				return false, err
			}
		}
		return false, nil
	}
	if _, active := s.inFlight[key]; active {
		return false, ErrAlreadyProcessing
	}
	if exists {
		s.inFlight[key] = struct{}{}
		if len(previous) != len(s.records) {
			if err := s.persistLocked(); err != nil {
				s.records = previous
				delete(s.inFlight, key)
				return false, err
			}
		}
		return true, nil
	}
	if len(s.records) >= maxEntries {
		s.records = previous
		return false, ErrReplayCapacity
	}
	s.records[key] = Record{
		SenderDeviceID: senderDeviceID,
		MessageID:      messageID,
		ExpiresAt:      expiresAt.UTC().Unix(),
		FirstSeenAt:    now.UTC().Unix(),
		State:          StatePending,
	}
	if err := s.persistLocked(); err != nil {
		s.records = previous
		return false, err
	}
	s.inFlight[key] = struct{}{}
	return true, nil
}

// Complete marks a successfully processed reservation as final.
func (s *Store) Complete(senderDeviceID, messageID string) error {
	if !validDeviceID(senderDeviceID) || !validMessageID(messageID) {
		return errors.New("sender DeviceID or message ID is invalid")
	}
	key := replayKey(senderDeviceID, messageID)
	s.mu.Lock()
	defer s.mu.Unlock()
	record, exists := s.records[key]
	if !exists {
		return errors.New("ERCP replay reservation does not exist")
	}
	if record.State == StateCompleted {
		delete(s.inFlight, key)
		return nil
	}
	record.State = StateCompleted
	s.records[key] = record
	if err := s.persistLocked(); err != nil {
		record.State = StatePending
		s.records[key] = record
		return err
	}
	delete(s.inFlight, key)
	return nil
}

// Abandon releases the local in-flight lock but preserves the pending record.
func (s *Store) Abandon(senderDeviceID, messageID string) {
	if !validDeviceID(senderDeviceID) || !validMessageID(messageID) {
		return
	}
	s.mu.Lock()
	delete(s.inFlight, replayKey(senderDeviceID, messageID))
	s.mu.Unlock()
}

func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 ||
		!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("replay cache must be a private regular file")
	}
	if info.Size() > maxFileBytes {
		return errors.New("replay cache exceeds size limit")
	}
	file, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil || len(data) > maxFileBytes {
		return errors.New("cannot read replay cache within size limit")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return errors.New("replay cache JSON is invalid")
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var disk diskStore
	if err := decoder.Decode(&disk); err != nil {
		return fmt.Errorf("decode replay cache: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("replay cache contains trailing JSON")
	}
	if disk.Version != storeVersion || len(disk.Records) > maxEntries {
		return errors.New("replay cache version or entry count invalid")
	}
	for _, record := range disk.Records {
		if !validDeviceID(record.SenderDeviceID) || !validMessageID(record.MessageID) ||
			record.ExpiresAt <= 0 || record.FirstSeenAt <= 0 ||
			(record.State != StatePending && record.State != StateCompleted) {
			return errors.New("replay cache contains invalid record")
		}
		key := replayKey(record.SenderDeviceID, record.MessageID)
		if _, exists := s.records[key]; exists {
			return errors.New("replay cache contains duplicate record")
		}
		s.records[key] = record
	}
	return nil
}

func (s *Store) persistLocked() error {
	records := make([]Record, 0, len(s.records))
	for _, record := range s.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].SenderDeviceID == records[j].SenderDeviceID {
			return records[i].MessageID < records[j].MessageID
		}
		return records[i].SenderDeviceID < records[j].SenderDeviceID
	})
	data, err := json.Marshal(diskStore{Version: storeVersion, Records: records})
	if err != nil || len(data) > maxFileBytes {
		return errors.New("replay cache serialization failed or exceeds size limit")
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(s.dir, ".replay-cache-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func validDeviceID(value string) bool {
	if len(value) != 58 || !strings.HasPrefix(value, "mido1-") {
		return false
	}
	for _, char := range value[6:] {
		if !((char >= 'a' && char <= 'z') || (char >= '2' && char <= '7')) {
			return false
		}
	}
	return true
}

func validMessageID(value string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == 16
}

func replayKey(senderDeviceID, messageID string) string {
	return senderDeviceID + "\x00" + messageID
}

func cloneRecords(source map[string]Record) map[string]Record {
	clone := make(map[string]Record, len(source))
	for key, record := range source {
		clone[key] = record
	}
	return clone
}
