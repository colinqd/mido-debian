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
	"strings"
	"sync"
	"time"

	"github.com/gowebpki/jcs"
)

const (
	fileName      = "ercp-replay.json"
	storeVersion  = 1
	maxStoreSize  = 16 << 20
	maxEntries    = 100000
	maxMessageAge = 24 * time.Hour
	maxClockSkew  = 5 * time.Minute
)

const (
	StatePending   = "pending"
	StateCompleted = "completed"
)

var (
	ErrAlreadyProcessing = errors.New("ERCP message is already being processed")
	ErrReservationAbsent = errors.New("ERCP message reservation does not exist")
)

type Entry struct {
	State     string `json:"state"`
	ExpiresAt int64  `json:"expires_at"`
}

type diskState struct {
	Version int              `json:"version"`
	Entries map[string]Entry `json:"entries"`
}

type Store struct {
	mu       sync.Mutex
	dir      string
	path     string
	entries  map[string]Entry
	inFlight map[string]struct{}
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("replay state directory must be an absolute path")
	}
	info, err := os.Lstat(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(stateDir, 0700); err != nil {
			return nil, fmt.Errorf("create replay state directory: %w", err)
		}
		info, err = os.Lstat(stateDir)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect replay state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("replay state path must be a real directory, not a symlink")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure replay state directory: %w", err)
	}
	store := &Store{
		dir:      stateDir,
		path:     filepath.Join(stateDir, fileName),
		entries:  make(map[string]Entry),
		inFlight: make(map[string]struct{}),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// Begin reserves a message before handler execution. New and pending messages
// return process=true; completed duplicates return false. Concurrent attempts
// for the same pending message are rejected.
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

	previous := cloneEntries(s.entries)
	for existingKey, entry := range s.entries {
		if entry.ExpiresAt <= now.Unix() {
			delete(s.entries, existingKey)
			delete(s.inFlight, existingKey)
		}
	}
	entry, exists := s.entries[key]
	if exists && entry.State == StateCompleted {
		if len(previous) != len(s.entries) {
			if err := s.persistLocked(); err != nil {
				s.entries = previous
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
		if len(previous) != len(s.entries) {
			if err := s.persistLocked(); err != nil {
				s.entries = previous
				delete(s.inFlight, key)
				return false, err
			}
		}
		return true, nil
	}
	if len(s.entries) >= maxEntries {
		s.entries = previous
		return false, errors.New("ERCP replay store capacity reached")
	}

	s.entries[key] = Entry{State: StatePending, ExpiresAt: expiresAt.UTC().Unix()}
	if err := s.persistLocked(); err != nil {
		s.entries = previous
		return false, err
	}
	s.inFlight[key] = struct{}{}
	return true, nil
}

func (s *Store) Complete(senderDeviceID, messageID string) error {
	if !validDeviceID(senderDeviceID) || !validMessageID(messageID) {
		return errors.New("sender DeviceID or ERCP message ID is invalid")
	}
	key := replayKey(senderDeviceID, messageID)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, exists := s.entries[key]
	if !exists {
		return ErrReservationAbsent
	}
	if entry.State == StateCompleted {
		delete(s.inFlight, key)
		return nil
	}
	entry.State = StateCompleted
	s.entries[key] = entry
	if err := s.persistLocked(); err != nil {
		entry.State = StatePending
		s.entries[key] = entry
		return err
	}
	delete(s.inFlight, key)
	return nil
}

// Abandon releases only the in-process reservation. Its durable pending record
// remains available for retry after a transient error or process restart.
func (s *Store) Abandon(senderDeviceID, messageID string) {
	if !validDeviceID(senderDeviceID) || !validMessageID(messageID) {
		return
	}
	s.mu.Lock()
	delete(s.inFlight, replayKey(senderDeviceID, messageID))
	s.mu.Unlock()
}

func (s *Store) State(senderDeviceID, messageID string) (Entry, bool) {
	if !validDeviceID(senderDeviceID) || !validMessageID(messageID) {
		return Entry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[replayKey(senderDeviceID, messageID)]
	return entry, ok
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect ERCP replay store: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("ERCP replay store must be a private regular file")
	}
	if info.Size() > maxStoreSize {
		return errors.New("ERCP replay store exceeds size limit")
	}
	file, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("open ERCP replay store: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStoreSize+1))
	if err != nil {
		return fmt.Errorf("read ERCP replay store: %w", err)
	}
	if len(data) > maxStoreSize {
		return errors.New("ERCP replay store exceeds size limit")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("ERCP replay store JSON is invalid: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var state diskState
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("decode ERCP replay store: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("ERCP replay store contains trailing JSON")
	}
	if state.Version != storeVersion || len(state.Entries) > maxEntries {
		return errors.New("ERCP replay store version or entry count is invalid")
	}
	if state.Entries == nil {
		state.Entries = make(map[string]Entry)
	}
	for key, entry := range state.Entries {
		senderID, messageID, ok := splitReplayKey(key)
		if !ok || !validDeviceID(senderID) || !validMessageID(messageID) ||
			entry.ExpiresAt <= 0 || (entry.State != StatePending && entry.State != StateCompleted) {
			return errors.New("ERCP replay store contains an invalid entry")
		}
	}
	s.entries = state.Entries
	return nil
}

func (s *Store) persistLocked() error {
	data, err := json.Marshal(diskState{Version: storeVersion, Entries: s.entries})
	if err != nil {
		return fmt.Errorf("encode ERCP replay store: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxStoreSize {
		return errors.New("ERCP replay store exceeds size limit")
	}
	temp, err := os.CreateTemp(s.dir, ".ercp-replay-*")
	if err != nil {
		return fmt.Errorf("create replay-store temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("secure replay-store temporary file: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write ERCP replay store: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync ERCP replay store: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close ERCP replay store: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return fmt.Errorf("replace ERCP replay store: %w", err)
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return fmt.Errorf("open replay-store directory: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync replay-store directory: %w", err)
	}
	return nil
}

func replayKey(senderDeviceID, messageID string) string {
	return senderDeviceID + ":" + messageID
}

func splitReplayKey(key string) (string, string, bool) {
	sender, messageID, ok := strings.Cut(key, ":")
	if !ok || strings.Contains(messageID, ":") {
		return "", "", false
	}
	return sender, messageID, true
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

func cloneEntries(source map[string]Entry) map[string]Entry {
	clone := make(map[string]Entry, len(source))
	for key, entry := range source {
		clone[key] = entry
	}
	return clone
}
