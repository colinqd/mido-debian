package session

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
	"sync"

	"github.com/gowebpki/jcs"
)

const (
	storeVersion  = 1
	storeFile     = "sessions.json"
	maxStoreBytes = 1 << 20
	maxSessions   = 256
	maxPresences  = 256
)

type SessionRecord struct {
	SessionID          string   `json:"session_id"`
	PeerDeviceID       string   `json:"peer_device_id"`
	State              State    `json:"state"`
	Transport          string   `json:"transport"`
	ClientNonce        string   `json:"client_nonce"`
	RequestedServices  []string `json:"requested_services"`
	AuthorizedServices []string `json:"authorized_services"`
	RequestedAt        int64    `json:"requested_at"`
	ExpiresAt          int64    `json:"expires_at"`
	UpdatedAt          int64    `json:"updated_at"`
	LastMessageID      string   `json:"last_message_id"`
	OfferDigest        string   `json:"offer_digest,omitempty"`
	AnswerDigest       string   `json:"answer_digest,omitempty"`
	RemoteStatus       string   `json:"remote_status,omitempty"`
	CloseReason        string   `json:"close_reason,omitempty"`
}

type PresenceRecord struct {
	PeerDeviceID string   `json:"peer_device_id"`
	Status       string   `json:"status"`
	Capabilities []string `json:"capabilities"`
	BootID       string   `json:"boot_id"`
	ObservedAt   int64    `json:"observed_at"`
	ExpiresAt    int64    `json:"expires_at"`
}

type diskStore struct {
	Version   int              `json:"version"`
	Sessions  []SessionRecord  `json:"sessions"`
	Presences []PresenceRecord `json:"presences"`
}

type Store struct {
	mu        sync.Mutex
	dir       string
	path      string
	sessions  map[string]SessionRecord
	presences map[string]PresenceRecord
}

func NewStore(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("session state directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("create session state directory: %w", err)
	}
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("session state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure session state directory: %w", err)
	}
	s := &Store{dir: stateDir, path: filepath.Join(stateDir, storeFile), sessions: map[string]SessionRecord{}, presences: map[string]PresenceRecord{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) GetSession(id string) (SessionRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.sessions[id]
	return cloneSession(r), ok
}

func (s *Store) ListSessions() []SessionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SessionRecord, 0, len(s.sessions))
	for _, r := range s.sessions {
		out = append(out, cloneSession(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out
}

func (s *Store) SaveSession(r SessionRecord) error {
	if err := validateSession(r); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, existed := s.sessions[r.SessionID]
	if !existed && len(s.sessions) >= maxSessions {
		return errors.New("session store capacity reached")
	}
	if existed && old.State != r.State && !CanTransition(old.State, r.State) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, old.State, r.State)
	}
	s.sessions[r.SessionID] = cloneSession(r)
	if err := s.persistLocked(); err != nil {
		if existed {
			s.sessions[r.SessionID] = old
		} else {
			delete(s.sessions, r.SessionID)
		}
		return err
	}
	return nil
}

func (s *Store) GetPresence(id string) (PresenceRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.presences[id]
	return clonePresence(r), ok
}

func (s *Store) ListPresences() []PresenceRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PresenceRecord, 0, len(s.presences))
	for _, r := range s.presences {
		out = append(out, clonePresence(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PeerDeviceID < out[j].PeerDeviceID })
	return out
}

func (s *Store) SavePresence(r PresenceRecord) error {
	if !validDeviceID(r.PeerDeviceID) || r.ObservedAt <= 0 || r.ExpiresAt <= r.ObservedAt || r.Status == "" || len(r.Status) > 32 || len(r.Capabilities) > 32 {
		return errors.New("presence record is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, existed := s.presences[r.PeerDeviceID]
	if !existed && len(s.presences) >= maxPresences {
		return errors.New("presence store capacity reached")
	}
	s.presences[r.PeerDeviceID] = clonePresence(r)
	if err := s.persistLocked(); err != nil {
		if existed {
			s.presences[r.PeerDeviceID] = old
		} else {
			delete(s.presences, r.PeerDeviceID)
		}
		return err
	}
	return nil
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("session store must be a private regular file")
	}
	if info.Size() > maxStoreBytes {
		return errors.New("session store exceeds size limit")
	}
	f, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStoreBytes+1))
	if err != nil || len(data) > maxStoreBytes {
		return errors.New("cannot read session store within size limit")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("session store JSON is invalid: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(canonical))
	dec.DisallowUnknownFields()
	var disk diskStore
	if err := dec.Decode(&disk); err != nil {
		return fmt.Errorf("decode session store: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("session store contains trailing JSON")
	}
	if disk.Version != storeVersion || len(disk.Sessions) > maxSessions || len(disk.Presences) > maxPresences {
		return errors.New("session store version or record count is invalid")
	}
	for _, r := range disk.Sessions {
		if err := validateSession(r); err != nil {
			return fmt.Errorf("invalid stored session: %w", err)
		}
		if _, exists := s.sessions[r.SessionID]; exists {
			return errors.New("duplicate stored session")
		}
		s.sessions[r.SessionID] = cloneSession(r)
	}
	for _, r := range disk.Presences {
		if !validDeviceID(r.PeerDeviceID) || r.ObservedAt <= 0 || r.ExpiresAt <= r.ObservedAt || r.Status == "" || len(r.Status) > 32 || len(r.Capabilities) > 32 {
			return errors.New("invalid stored presence")
		}
		if _, exists := s.presences[r.PeerDeviceID]; exists {
			return errors.New("duplicate stored presence")
		}
		s.presences[r.PeerDeviceID] = clonePresence(r)
	}
	return nil
}

func (s *Store) persistLocked() error {
	disk := diskStore{Version: storeVersion}
	for _, r := range s.sessions {
		disk.Sessions = append(disk.Sessions, cloneSession(r))
	}
	for _, r := range s.presences {
		disk.Presences = append(disk.Presences, clonePresence(r))
	}
	sort.Slice(disk.Sessions, func(i, j int) bool { return disk.Sessions[i].SessionID < disk.Sessions[j].SessionID })
	sort.Slice(disk.Presences, func(i, j int) bool { return disk.Presences[i].PeerDeviceID < disk.Presences[j].PeerDeviceID })
	data, err := json.Marshal(disk)
	if err != nil || len(data) > maxStoreBytes {
		return errors.New("session store serialization failed or exceeds size limit")
	}
	data = append(data, '\n')
	f, err := os.CreateTemp(s.dir, ".sessions-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func validateSession(r SessionRecord) error {
	if !validIdentifier(r.SessionID, 64) || !validDeviceID(r.PeerDeviceID) || r.Transport != "webrtc" ||
		!validBase64URL(r.ClientNonce, 16) || !validMessageID(r.LastMessageID) ||
		r.RequestedAt <= 0 || r.ExpiresAt <= r.RequestedAt || r.UpdatedAt < r.RequestedAt || r.UpdatedAt > r.ExpiresAt ||
		len(r.RequestedServices) == 0 || len(r.RequestedServices) > 16 || len(r.AuthorizedServices) > 16 {
		return errors.New("session record fields are invalid")
	}
	if _, ok := transitions[r.State]; !ok && r.State != Closed && r.State != Rejected && r.State != Expired && r.State != Failed {
		return errors.New("session state is invalid")
	}
	requested := map[string]bool{}
	for _, id := range r.RequestedServices {
		if !validIdentifier(id, 64) || requested[id] {
			return errors.New("requested service IDs are invalid or duplicated")
		}
		requested[id] = true
	}
	authorized := map[string]bool{}
	for _, id := range r.AuthorizedServices {
		if !requested[id] || authorized[id] {
			return errors.New("authorized services must be a unique subset of requested services")
		}
		authorized[id] = true
	}
	for _, digest := range []string{r.OfferDigest, r.AnswerDigest} {
		if digest != "" && !validBase64URL(digest, 32) {
			return errors.New("SDP digest is invalid")
		}
	}
	return nil
}

func cloneSession(r SessionRecord) SessionRecord {
	r.RequestedServices = append([]string(nil), r.RequestedServices...)
	r.AuthorizedServices = append([]string(nil), r.AuthorizedServices...)
	return r
}

func clonePresence(r PresenceRecord) PresenceRecord {
	r.Capabilities = append([]string(nil), r.Capabilities...)
	return r
}

func validDeviceID(value string) bool {
	if len(value) != 58 || len(value) < 6 || value[:6] != "mido1-" {
		return false
	}
	for _, c := range value[6:] {
		if !((c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')) {
			return false
		}
	}
	return true
}

func validMessageID(value string) bool { return validBase64URL(value, 16) }

func validBase64URL(value string, size int) bool {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == size
}

func validIdentifier(value string, max int) bool {
	if value == "" || len(value) > max {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}
