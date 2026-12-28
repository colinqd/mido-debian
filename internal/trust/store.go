package trust

import (
	"bytes"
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

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/identity"
)

const (
	storeVersion     = 1
	fileName         = "trusted-peers.json"
	maxFileBytes     = 1 << 20
	maxPeers         = 256
	fingerprintChars = 20
)

type Status string

const (
	StatusPending Status = "pending"
	StatusTrusted Status = "trusted"
	StatusRevoked Status = "revoked"
)

var (
	ErrPeerAlreadyKnown = errors.New("peer is already present in the trust store")
	ErrPeerNotFound     = errors.New("peer is not present in the trust store")
	ErrPeerNotPending   = errors.New("peer is not awaiting approval")
	ErrFingerprint      = errors.New("pairing fingerprint does not match")
	ErrKeyChange        = errors.New("peer keys changed; explicit re-pairing is required")
)

type PeerRecord struct {
	Bundle      identity.PublicBundle `json:"bundle"`
	Fingerprint string                `json:"fingerprint"`
	Status      Status                `json:"status"`
	AddedAt     int64                 `json:"added_at"`
	ApprovedAt  int64                 `json:"approved_at,omitempty"`
	RevokedAt   int64                 `json:"revoked_at,omitempty"`
}

type diskStore struct {
	Version int          `json:"version"`
	Peers   []PeerRecord `json:"peers"`
}

type Store struct {
	mu    sync.Mutex
	dir   string
	path  string
	peers map[string]PeerRecord
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("trust state directory must be absolute")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("create trust state directory: %w", err)
	}
	info, err := os.Lstat(stateDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("trust state path must be a real directory")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure trust state directory: %w", err)
	}
	store := &Store{
		dir:   stateDir,
		path:  filepath.Join(stateDir, fileName),
		peers: make(map[string]PeerRecord),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// Fingerprint returns a 100-bit short authentication string derived from the
// DeviceID. Both operators must compare it over an independent trusted channel.
func Fingerprint(bundle identity.PublicBundle) (string, error) {
	if err := identity.ValidatePublicBundle(bundle); err != nil {
		return "", err
	}
	deviceID := strings.TrimPrefix(bundle.DeviceID, "mido1-")
	if len(deviceID) < fingerprintChars {
		return "", errors.New("device ID is too short")
	}
	return strings.ToUpper(deviceID[:fingerprintChars]), nil
}

// ImportPending stores a public bundle without trusting it. The returned
// fingerprint must be compared independently before Approve can succeed.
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
	if current, exists := s.peers[bundle.DeviceID]; exists {
		if current.Bundle != bundle {
			return "", ErrKeyChange
		}
		return "", ErrPeerAlreadyKnown
	}
	if len(s.peers) >= maxPeers {
		return "", errors.New("trust store peer limit reached")
	}

	s.peers[bundle.DeviceID] = PeerRecord{
		Bundle:      bundle,
		Fingerprint: fingerprint,
		Status:      StatusPending,
		AddedAt:     now,
	}
	if err := s.persist(); err != nil {
		delete(s.peers, bundle.DeviceID)
		return "", err
	}
	return fingerprint, nil
}

// Approve trusts a pending peer only when the locally entered fingerprint
// matches the value obtained from an independent authenticated channel.
func (s *Store) Approve(deviceID, expectedFingerprint string, now int64) error {
	if now <= 0 {
		return errors.New("invalid approval timestamp")
	}
	entered := strings.ToUpper(strings.TrimSpace(expectedFingerprint))
	s.mu.Lock()
	defer s.mu.Unlock()

	record, exists := s.peers[deviceID]
	if !exists {
		return ErrPeerNotFound
	}
	if record.Status != StatusPending {
		return ErrPeerNotPending
	}
	if len(entered) != fingerprintChars ||
		subtle.ConstantTimeCompare([]byte(record.Fingerprint), []byte(entered)) != 1 {
		return ErrFingerprint
	}
	if now < record.AddedAt {
		return errors.New("approval timestamp precedes peer import")
	}

	record.Status = StatusTrusted
	record.ApprovedAt = now
	s.peers[deviceID] = record
	if err := s.persist(); err != nil {
		record.Status = StatusPending
		record.ApprovedAt = 0
		s.peers[deviceID] = record
		return err
	}
	return nil
}

// GetTrusted exposes only explicitly approved peers to authentication code.
func (s *Store) GetTrusted(deviceID string) (identity.PublicBundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, exists := s.peers[deviceID]
	if !exists {
		return identity.PublicBundle{}, ErrPeerNotFound
	}
	if record.Status != StatusTrusted {
		return identity.PublicBundle{}, fmt.Errorf("peer is not trusted (status %q)", record.Status)
	}
	return record.Bundle, nil
}

// Revoke is a local administrative operation. Mail messages cannot invoke it.
func (s *Store) Revoke(deviceID string, now int64) error {
	if now <= 0 {
		return errors.New("invalid revocation timestamp")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	record, exists := s.peers[deviceID]
	if !exists {
		return ErrPeerNotFound
	}
	if record.Status == StatusRevoked {
		return nil
	}
	if record.Status != StatusTrusted {
		return ErrPeerNotPending
	}
	if now < record.ApprovedAt {
		return errors.New("revocation timestamp precedes approval")
	}

	previous := record
	record.Status = StatusRevoked
	record.RevokedAt = now
	s.peers[deviceID] = record
	if err := s.persist(); err != nil {
		s.peers[deviceID] = previous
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
	sort.Slice(records, func(i, j int) bool {
		return records[i].Bundle.DeviceID < records[j].Bundle.DeviceID
	})
	return records
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 ||
		!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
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
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("trust store JSON is invalid: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var disk diskStore
	if err := decoder.Decode(&disk); err != nil {
		return fmt.Errorf("decode trust store: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trust store contains trailing JSON")
	}
	if disk.Version != storeVersion || len(disk.Peers) > maxPeers {
		return errors.New("trust store version or peer count is invalid")
	}
	for _, record := range disk.Peers {
		fingerprint, err := Fingerprint(record.Bundle)
		if err != nil || fingerprint != record.Fingerprint {
			return errors.New("trust store contains invalid peer fingerprint")
		}
		if record.AddedAt <= 0 {
			return errors.New("trust store contains invalid import timestamp")
		}
		switch record.Status {
		case StatusPending:
			if record.ApprovedAt != 0 || record.RevokedAt != 0 {
				return errors.New("pending peer has approval or revocation timestamp")
			}
		case StatusTrusted:
			if record.ApprovedAt < record.AddedAt || record.RevokedAt != 0 {
				return errors.New("trusted peer has invalid timestamps")
			}
		case StatusRevoked:
			if record.ApprovedAt < record.AddedAt ||
				record.RevokedAt < record.ApprovedAt {
				return errors.New("revoked peer has invalid timestamps")
			}
		default:
			return errors.New("trust store contains invalid peer status")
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
	sort.Slice(records, func(i, j int) bool {
		return records[i].Bundle.DeviceID < records[j].Bundle.DeviceID
	})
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
