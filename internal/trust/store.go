// Package trust stores explicitly approved peer public identities.
package trust

import (
	"bytes"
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

	"github.com/colinqd/mido-debian/internal/identity"
)

const (
	fileName     = "peer-trust.json"
	storeVersion = 1
	maxStoreSize = 1 << 20
	maxPeers     = 256
)

const (
	StatusPending = "pending"
	StatusTrusted = "trusted"
)

var (
	ErrPeerExists       = errors.New("peer already exists in trust store")
	ErrPeerNotFound     = errors.New("peer not found in trust store")
	ErrFingerprintCheck = errors.New("peer fingerprint confirmation does not match")
	ErrNotPending       = errors.New("peer is not awaiting approval")
)

type Peer struct {
	Bundle     identity.PublicBundle `json:"bundle"`
	Status     string                 `json:"status"`
	AddedAt    int64                  `json:"added_at"`
	ApprovedAt int64                  `json:"approved_at,omitempty"`
}

type diskState struct {
	Version int             `json:"version"`
	Peers   map[string]Peer `json:"peers"`
}

type Store struct {
	mu    sync.RWMutex
	dir   string
	path  string
	peers map[string]Peer
}

// New opens the local trust store, creating a private state directory when
// needed. Peer records are loaded but never auto-approved.
func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("trust state directory must be an absolute path")
	}
	info, err := os.Lstat(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(stateDir, 0700); err != nil {
			return nil, fmt.Errorf("create trust state directory: %w", err)
		}
		info, err = os.Lstat(stateDir)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect trust state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("trust state path must be a real directory, not a symlink")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure trust state directory: %w", err)
	}

	store := &Store{
		dir:   stateDir,
		path:  filepath.Join(stateDir, fileName),
		peers: make(map[string]Peer),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// AddPending imports a public bundle as untrusted. It cannot be used to
// authenticate mail until Approve confirms both key fingerprints locally.
func (s *Store) AddPending(bundle identity.PublicBundle, now time.Time) error {
	if err := identity.ValidatePublicBundle(bundle); err != nil {
		return fmt.Errorf("invalid peer public bundle: %w", err)
	}
	if now.IsZero() || now.Unix() <= 0 {
		return errors.New("peer import time is invalid")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.peers[bundle.DeviceID]; exists {
		return ErrPeerExists
	}
	if len(s.peers) >= maxPeers {
		return errors.New("trust store peer limit reached")
	}

	s.peers[bundle.DeviceID] = Peer{
		Bundle:  bundle,
		Status:  StatusPending,
		AddedAt: now.UTC().Unix(),
	}
	if err := s.persistLocked(); err != nil {
		delete(s.peers, bundle.DeviceID)
		return err
	}
	return nil
}

// Approve promotes a pending identity only when the operator supplies both
// fingerprints obtained through an independent authenticated channel.
func (s *Store) Approve(deviceID, signingKeyID, hpkeKeyID string, now time.Time) error {
	if strings.TrimSpace(deviceID) == "" || strings.TrimSpace(signingKeyID) == "" ||
		strings.TrimSpace(hpkeKeyID) == "" || now.IsZero() || now.Unix() <= 0 {
		return errors.New("peer approval requires device ID, both key fingerprints, and a valid time")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	peer, exists := s.peers[deviceID]
	if !exists {
		return ErrPeerNotFound
	}
	if peer.Status != StatusPending {
		return ErrNotPending
	}
	if peer.Bundle.SigningKeyID != signingKeyID || peer.Bundle.HPKEKeyID != hpkeKeyID {
		return ErrFingerprintCheck
	}

	peer.Status = StatusTrusted
	peer.ApprovedAt = now.UTC().Unix()
	s.peers[deviceID] = peer
	if err := s.persistLocked(); err != nil {
		peer.Status = StatusPending
		peer.ApprovedAt = 0
		s.peers[deviceID] = peer
		return err
	}
	return nil
}

// Trusted returns only explicitly approved peers. Pending entries are invisible
// to authentication code.
func (s *Store) Trusted(deviceID string) (identity.PublicBundle, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	peer, exists := s.peers[deviceID]
	if !exists || peer.Status != StatusTrusted {
		return identity.PublicBundle{}, false
	}
	return peer.Bundle, true
}

func (s *Store) Get(deviceID string) (Peer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	peer, exists := s.peers[deviceID]
	return peer, exists
}

func (s *Store) List() []Peer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	peers := make([]Peer, 0, len(s.peers))
	for _, peer := range s.peers {
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, j int) bool {
		return peers[i].Bundle.DeviceID < peers[j].Bundle.DeviceID
	})
	return peers
}

// Remove revokes an identity locally. The caller must be an explicit local
// administrative action; no mail message can invoke this method.
func (s *Store) Remove(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	peer, exists := s.peers[deviceID]
	if !exists {
		return ErrPeerNotFound
	}
	delete(s.peers, deviceID)
	if err := s.persistLocked(); err != nil {
		s.peers[deviceID] = peer
		return err
	}
	return nil
}

func (s *Store) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect peer trust store: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("peer trust store must be a private regular file")
	}
	if info.Size() > maxStoreSize {
		return errors.New("peer trust store exceeds size limit")
	}

	file, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("open peer trust store: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStoreSize+1))
	if err != nil {
		return fmt.Errorf("read peer trust store: %w", err)
	}
	if len(data) > maxStoreSize {
		return errors.New("peer trust store exceeds size limit")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("peer trust store JSON is invalid: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	var state diskState
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("decode peer trust store: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("peer trust store contains trailing JSON")
	}
	if state.Version != storeVersion || len(state.Peers) > maxPeers {
		return errors.New("peer trust store version or peer count is invalid")
	}
	if state.Peers == nil {
		state.Peers = make(map[string]Peer)
	}
	for id, peer := range state.Peers {
		if err := identity.ValidatePublicBundle(peer.Bundle); err != nil {
			return fmt.Errorf("peer %q has invalid public bundle: %w", id, err)
		}
		if id != peer.Bundle.DeviceID || peer.AddedAt <= 0 {
			return fmt.Errorf("peer %q has inconsistent identity metadata", id)
		}
		switch peer.Status {
		case StatusPending:
			if peer.ApprovedAt != 0 {
				return fmt.Errorf("pending peer %q has approval timestamp", id)
			}
		case StatusTrusted:
			if peer.ApprovedAt <= 0 || peer.ApprovedAt < peer.AddedAt {
				return fmt.Errorf("trusted peer %q has invalid approval timestamp", id)
			}
		default:
			return fmt.Errorf("peer %q has invalid trust status", id)
		}
	}
	s.peers = state.Peers
	return nil
}

func (s *Store) persistLocked() error {
	data, err := json.Marshal(diskState{Version: storeVersion, Peers: s.peers})
	if err != nil {
		return fmt.Errorf("encode peer trust store: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxStoreSize {
		return errors.New("peer trust store exceeds size limit")
	}

	temp, err := os.CreateTemp(s.dir, ".peer-trust-*")
	if err != nil {
		return fmt.Errorf("create trust-store temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("secure trust-store temporary file: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write trust store: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync trust store: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close trust store: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return fmt.Errorf("replace trust store: %w", err)
	}

	dir, err := os.Open(s.dir)
	if err != nil {
		return fmt.Errorf("open trust-store directory: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync trust-store directory: %w", err)
	}
	return nil
}
