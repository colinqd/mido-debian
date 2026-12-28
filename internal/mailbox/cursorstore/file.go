// Package cursorstore persists the IMAP UID checkpoint on local storage.
package cursorstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

const (
	stateFileName = "imap-cursor.json"
	stateVersion  = 1
	maxStateBytes = 4096
)

type Store struct {
	dir  string
	path string
}

type diskState struct {
	Version     int    `json:"version"`
	UIDValidity uint32 `json:"uid_validity"`
	UID         uint32 `json:"uid"`
}

func New(stateDir string) (*Store, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errors.New("state directory must be an absolute path")
	}
	info, err := os.Lstat(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(stateDir, 0700); err != nil {
			return nil, fmt.Errorf("create state directory: %w", err)
		}
		info, err = os.Lstat(stateDir)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("state path must be a real directory, not a symlink")
	}
	if err := os.Chmod(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("secure state directory: %w", err)
	}
	return &Store{
		dir:  stateDir,
		path: filepath.Join(stateDir, stateFileName),
	}, nil
}

// Load returns a zero cursor when no checkpoint exists. It fails closed on
// symlinks, permissive file modes, malformed JSON, or unsupported versions.
func (s *Store) Load() (mailbox.Cursor, error) {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return mailbox.Cursor{}, nil
	}
	if err != nil {
		return mailbox.Cursor{}, fmt.Errorf("inspect IMAP cursor: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return mailbox.Cursor{}, errors.New("IMAP cursor must be a private regular file")
	}
	if info.Size() > maxStateBytes {
		return mailbox.Cursor{}, errors.New("IMAP cursor file exceeds size limit")
	}

	file, err := os.Open(s.path)
	if err != nil {
		return mailbox.Cursor{}, fmt.Errorf("open IMAP cursor: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxStateBytes+1))
	if err != nil {
		return mailbox.Cursor{}, fmt.Errorf("read IMAP cursor: %w", err)
	}
	if len(data) > maxStateBytes {
		return mailbox.Cursor{}, errors.New("IMAP cursor file exceeds size limit")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state diskState
	if err := decoder.Decode(&state); err != nil {
		return mailbox.Cursor{}, fmt.Errorf("decode IMAP cursor: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return mailbox.Cursor{}, errors.New("IMAP cursor contains multiple JSON values")
		}
		return mailbox.Cursor{}, fmt.Errorf("read IMAP cursor trailer: %w", err)
	}
	if state.Version != stateVersion {
		return mailbox.Cursor{}, fmt.Errorf("unsupported IMAP cursor version %d", state.Version)
	}
	return mailbox.Cursor{UIDValidity: state.UIDValidity, UID: state.UID}, nil
}

// Save atomically replaces the checkpoint with a 0600 file and fsyncs both
// the file and its parent directory before returning.
func (s *Store) Save(cursor mailbox.Cursor) error {
	data, err := json.Marshal(diskState{
		Version:     stateVersion,
		UIDValidity: cursor.UIDValidity,
		UID:         cursor.UID,
	})
	if err != nil {
		return fmt.Errorf("encode IMAP cursor: %w", err)
	}
	data = append(data, '\n')

	file, err := os.CreateTemp(s.dir, ".imap-cursor-*")
	if err != nil {
		return fmt.Errorf("create IMAP cursor temporary file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)

	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return fmt.Errorf("secure IMAP cursor temporary file: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write IMAP cursor: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync IMAP cursor: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close IMAP cursor: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return fmt.Errorf("replace IMAP cursor: %w", err)
	}

	dir, err := os.Open(s.dir)
	if err != nil {
		return fmt.Errorf("open state directory for sync: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync state directory: %w", err)
	}
	return nil
}
