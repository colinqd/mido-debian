package trust

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/colinqd/mido-debian/internal/identity"
)

const (
	storeVersion = 1
	fileName = "trusted-peers.json"
	maxFileBytes = 1 << 20
)

type Status string

const (
	StatusPending Status = "pending"
	StatusTrusted Status = "trusted"
	StatusRevoked Status = "revoked"
)

var (
	ErrPeerAlreadyKnown = errors.New("peer is already present in the trust store")
	ErrPeerNotFound = errors.New("peer is not present in the trust store")
	ErrPeerNotPending = errors.New("peer is not awaiting approval")
	ErrFingerprint = errors.New("pairing fingerprint does not match")
	ErrKeyChange = errors.New("peer keys changed; explicit re-pairing is required")
)

type PeerRecord struct {
	Bundle identity.PublicBundle `json:"bundle"`
	Fingerprint string `json:"fingerprint"`
	Status Status `json:"status"`
	AddedAt int64 `json:"added_at"`
	ApprovedAt int64 `json:"approved_at,omitempty"`
	RevokedAt int64 `json:"revoked_at,omitempty"`
}
type diskStore struct {
	Version int `json:"version"`
	Peers []PeerRecord `json:"peers"`
}
type Store struct {
	mu sync.Mutex
	dir string
	path string
	peers map[string]PeerRecord
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("trust state directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("trust state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, err
	}
	s := &Store{dir: stateDir, path: filepath.Join(stateDir, fileName), peers: make(map[string]PeerRecord)}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func Fingerprint(bundle identity.PublicBundle) (string, error) {
	if err := identity.ValidatePublicBundle(bundle); err != nil {
		return "", err
	}
	id := strings.TrimPrefix(bundle.DeviceID, "mido1-")
	if len(id) < 10 {
		return "", errors.New("device ID is too short")
	}
	return strings.ToUpper(id[:10]), nil
}

func (s *Store) ImportPending(bundle identity.PublicBundle, now int64) (string, error) {
	if err := identity.ValidatePublicBundle(bundle); err != nil {
		return "", err
	}
	if now <= 0 {
		return "", errors.New("invalid pairing timestamp")
	}
	fingerprint, err := Fingerprint(bundle)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.peers[bundle.DeviceID]; ok {
		if current.Bundle != bundle {
			return "", ErrKeyChange
		}
		return "", ErrPeerAlreadyKnown
	}
	s.peers[bundle.DeviceID] = PeerRecord{
		Bundle: bundle, Fingerprint: fingerprint, Status: StatusPending, AddedAt: now,
	}
	if err := s.persist(); err != nil {
		delete(s.peers, bundle.DeviceID)
		return "", err
	}
	return fingerprint, nil
}

func (s *Store) Approve(deviceID, expectedFingerprint string, now int64) error {
	if now <= 0 {
		return errors.New("invalid approval timestamp")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.peers[deviceID]
	if !ok {
		return ErrPeerNotFound
	}
	if record.Status != StatusPending {
		return ErrPeerNotPending
	}
	if subtle.ConstantTimeCompare([]byte(record.Fingerprint), []byte(strings.ToUpper(expectedFingerprint))) != 1 {
		return ErrFingerprint
	}
	record.Status, record.ApprovedAt = StatusTrusted, now
	s.peers[deviceID] = record
	if err := s.persist(); err != nil {
		record.Status, record.ApprovedAt = StatusPending, 0
		s.peers[deviceID] = record
		return err
	}
	return nil
}

func (s *Store) GetTrusted(deviceID string) (identity.PublicBundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.peers[deviceID]
	if !ok {
		return identity.PublicBundle{}, ErrPeerNotFound
	}
	if record.Status != StatusTrusted {
		return identity.PublicBundle{}, fmt.Errorf("peer is not trusted (status %q)", record.Status)
	}
	return record.Bundle, nil
}

func (s *Store) Revoke(deviceID string, now int64) error {
	if now <= 0 {
		return errors.New("invalid revocation timestamp")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.peers[deviceID]
	if !ok {
		return ErrPeerNotFound
	}
	if record.Status == StatusRevoked {
		return nil
	}
	old := record
	record.Status, record.RevokedAt = StatusRevoked, now
	s.peers[deviceID] = record
	if err := s.persist(); err != nil {
		s.peers[deviceID] = old
		return err
	}
	return nil
}

func (s *Store) List() []PeerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	records := make([]PeerRecord, 0, len(s.peers))
	for _, record := range s.peers {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Bundle.DeviceID < records[j].Bundle.DeviceID })
	return records
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("trust store must be a private regular file")
	}
	if info.Size() > maxFileBytes {
		return errors.New("trust store exceeds size limit")
	}
	file, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil || len(data) > maxFileBytes {
		return errors.New("cannot read trust store within size limit")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var disk diskStore
	if err := decoder.Decode(&disk); err != nil {
		return fmt.Errorf("decode trust store: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trust store contains trailing JSON")
	}
	if disk.Version != storeVersion {
		return errors.New("unsupported trust store version")
	}
	for _, record := range disk.Peers {
		fp, err := Fingerprint(record.Bundle)
		if err != nil || fp != record.Fingerprint {
			return errors.New("trust store contains invalid peer fingerprint")
		}
		if record.Status != StatusPending && record.Status != StatusTrusted && record.Status != StatusRevoked {
			return errors.New("trust store contains invalid peer status")
		}
		if record.AddedAt <= 0 || (record.Status == StatusTrusted && record.ApprovedAt <= 0) ||
			(record.Status == StatusRevoked && record.RevokedAt <= 0) {
			return errors.New("trust store contains invalid peer timestamps")
		}
		if _, exists := s.peers[record.Bundle.DeviceID]; exists {
			return errors.New("trust store contains duplicate peers")
		}
		s.peers[record.Bundle.DeviceID] = record
	}
	return nil
}

func (s *Store) persist() error {
	records := make([]PeerRecord, 0, len(s.peers))
	for _, record := range s.peers {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Bundle.DeviceID < records[j].Bundle.DeviceID })
	data, err := json.Marshal(diskStore{Version: storeVersion, Peers: records})
	if err != nil || len(data) > maxFileBytes {
		return errors.New("trust store serialization failed or exceeds size limit")
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(s.dir, ".trusted-peers-*")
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
