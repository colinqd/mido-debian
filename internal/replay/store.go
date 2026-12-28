package replay

import (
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
)

const (
	storeVersion = 1
	fileName = "replay-cache.json"
	maxFileBytes = 4 << 20
	maxEntries = 50000
)

var (
	ErrReplayDetected = errors.New("ERCP message ID has already been accepted")
	ErrReplayCapacity = errors.New("ERCP replay cache is full")
)

type Record struct {
	SenderDeviceID string `json:"sender_device_id"`
	MessageID string `json:"message_id"`
	ExpiresAt int64 `json:"expires_at"`
	FirstSeenAt int64 `json:"first_seen_at"`
}
type diskStore struct {
	Version int `json:"version"`
	Records []Record `json:"records"`
}
type Store struct {
	mu sync.Mutex
	dir string
	path string
	records map[string]Record
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) { return nil, errors.New("replay state directory must be absolute") }
	if err := os.MkdirAll(stateDir, 0700); err != nil { return nil, err }
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("replay state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil { return nil, err }
	s := &Store{dir: stateDir, path: filepath.Join(stateDir, fileName), records: make(map[string]Record)}
	if err := s.load(); err != nil { return nil, err }
	return s, nil
}

// Accept persists a seen ID before handling the associated action. Call only
// after signature, recipient, and expiry checks; handlers still need an
// idempotency strategy for crashes between this write and a side effect.
func (s *Store) Accept(senderDeviceID, messageID string, expiresAt, now time.Time) error {
	if senderDeviceID == "" || len(senderDeviceID) > 128 || strings.ContainsAny(senderDeviceID, "\r\n\x00") {
		return errors.New("replay sender DeviceID is invalid")
	}
	id, err := base64.RawURLEncoding.DecodeString(messageID)
	if err != nil || len(id) != 16 { return errors.New("message ID must be 128-bit base64url") }
	if now.Unix() <= 0 || !expiresAt.After(now) { return errors.New("replay expiry is invalid") }

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, record := range s.records {
		if record.ExpiresAt <= now.Unix() { delete(s.records, key) }
	}
	key := senderDeviceID + "\x00" + messageID
	if record, ok := s.records[key]; ok && record.ExpiresAt > now.Unix() { return ErrReplayDetected }
	if len(s.records) >= maxEntries { return ErrReplayCapacity }
	s.records[key] = Record{SenderDeviceID: senderDeviceID, MessageID: messageID, ExpiresAt: expiresAt.Unix(), FirstSeenAt: now.Unix()}
	if err := s.persist(); err != nil {
		delete(s.records, key)
		return err
	}
	return nil
}

func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) { return nil }
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("replay cache must be a private regular file")
	}
	if info.Size() > maxFileBytes { return errors.New("replay cache exceeds size limit") }
	file, err := os.Open(s.path)
	if err != nil { return err }
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil || len(data) > maxFileBytes { return errors.New("cannot read replay cache within size limit") }
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var disk diskStore
	if err := decoder.Decode(&disk); err != nil { return fmt.Errorf("decode replay cache: %w", err) }
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) { return errors.New("replay cache contains trailing JSON") }
	if disk.Version != storeVersion || len(disk.Records) > maxEntries { return errors.New("replay cache version or entry count invalid") }
	for _, record := range disk.Records {
		id, err := base64.RawURLEncoding.DecodeString(record.MessageID)
		if err != nil || len(id) != 16 || record.SenderDeviceID == "" || len(record.SenderDeviceID) > 128 ||
			record.ExpiresAt <= 0 || record.FirstSeenAt <= 0 {
			return errors.New("replay cache contains invalid record")
		}
		key := record.SenderDeviceID + "\x00" + record.MessageID
		if _, ok := s.records[key]; ok { return errors.New("replay cache contains duplicate record") }
		s.records[key] = record
	}
	return nil
}

func (s *Store) persist() error {
	records := make([]Record, 0, len(s.records))
	for _, record := range s.records { records = append(records, record) }
	sort.Slice(records, func(i, j int) bool {
		if records[i].SenderDeviceID == records[j].SenderDeviceID { return records[i].MessageID < records[j].MessageID }
		return records[i].SenderDeviceID < records[j].SenderDeviceID
	})
	data, err := json.Marshal(diskStore{Version: storeVersion, Records: records})
	if err != nil || len(data) > maxFileBytes { return errors.New("replay cache serialization failed or exceeds size limit") }
	data = append(data, '\n')
	temp, err := os.CreateTemp(s.dir, ".replay-cache-*")
	if err != nil { return err }
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil { _ = temp.Close(); return err }
	if _, err := temp.Write(data); err != nil { _ = temp.Close(); return err }
	if err := temp.Sync(); err != nil { _ = temp.Close(); return err }
	if err := temp.Close(); err != nil { return err }
	if err := os.Rename(tempPath, s.path); err != nil { return err }
	dir, err := os.Open(s.dir)
	if err != nil { return err }
	defer dir.Close()
	return dir.Sync()
}
