package replay

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplayPersistsAcrossRestartAndScopesBySender(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_798_000_000, 0)
	id := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))
	store, err := New(dir)
	if err != nil { t.Fatal(err) }
	if err := store.Accept("mido1-peer", id, now.Add(time.Hour), now); err != nil { t.Fatal(err) }
	if err := store.Accept("mido1-peer", id, now.Add(time.Hour), now); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("duplicate error=%v", err)
	}
	reloaded, err := New(dir)
	if err != nil { t.Fatal(err) }
	if err := reloaded.Accept("mido1-peer", id, now.Add(time.Hour), now); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("restart duplicate error=%v", err)
	}
	if err := reloaded.Accept("mido1-other", id, now.Add(time.Hour), now); err != nil {
		t.Fatalf("different sender namespace rejected: %v", err)
	}
}

func TestReplayPrunesExpiredRecords(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil { t.Fatal(err) }
	now := time.Unix(1_798_000_000, 0)
	id1 := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))
	id2 := base64.RawURLEncoding.EncodeToString([]byte("fedcba9876543210"))
	if err := store.Accept("peer", id1, now.Add(time.Second), now); err != nil { t.Fatal(err) }
	later := now.Add(2 * time.Second)
	if err := store.Accept("peer", id2, later.Add(time.Minute), later); err != nil { t.Fatal(err) }
	if store.Count() != 1 { t.Fatalf("expired records not pruned: %d", store.Count()) }
}

func TestReplayRejectsInvalidIDAndSymlink(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil { t.Fatal(err) }
	now := time.Now()
	if err := store.Accept("peer", "bad", now.Add(time.Minute), now); err == nil { t.Fatal("invalid ID accepted") }
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("{\"version\":1,\"records\":[]}"), 0600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, filepath.Join(dir, fileName)); err != nil { t.Fatal(err) }
	if _, err := New(dir); err == nil { t.Fatal("replay cache symlink accepted") }
}
