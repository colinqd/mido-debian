package replay

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/identity"
)

func replayIDs(t *testing.T) (string, string) {
	t.Helper()
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return peer.PublicBundle().DeviceID, "AAAAAAAAAAAAAAAAAAAAAA"
}

func TestReplayBeginCompleteAndRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := replayIDs(t)
	now := time.Unix(1_798_000_000, 0)
	expires := now.Add(time.Hour)

	process, err := store.Begin(sender, messageID, expires, now)
	if err != nil || !process {
		t.Fatalf("first Begin = %v, %v", process, err)
	}
	if _, err := store.Begin(sender, messageID, expires, now); !errors.Is(err, ErrAlreadyProcessing) {
		t.Fatalf("concurrent Begin error = %v", err)
	}
	if err := store.Complete(sender, messageID); err != nil {
		t.Fatal(err)
	}
	if process, err := store.Begin(sender, messageID, expires, now); err != nil || process {
		t.Fatalf("completed duplicate Begin = %v, %v", process, err)
	}

	reloaded, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if process, err := reloaded.Begin(sender, messageID, expires, now); err != nil || process {
		t.Fatalf("restart duplicate Begin = %v, %v", process, err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("replay store permissions = %04o, want 0600", info.Mode().Perm())
	}
}

func TestPendingReservationResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := replayIDs(t)
	now := time.Unix(1_798_000_000, 0)
	if process, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("first Begin = %v, %v", process, err)
	}

	reloaded, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if process, err := reloaded.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("pending reservation did not resume: %v, %v", process, err)
	}
	if err := reloaded.Complete(sender, messageID); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonRetainsPendingReservationForRetry(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := replayIDs(t)
	now := time.Unix(1_798_000_000, 0)
	if _, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	store.Abandon(sender, messageID)
	if process, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("retry after Abandon = %v, %v", process, err)
	}
}

func TestReplayScopesBySenderAndPrunesExpiry(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	senderA, messageID := replayIDs(t)
	senderB, _ := replayIDs(t)
	now := time.Unix(1_798_000_000, 0)
	if _, err := store.Begin(senderA, messageID, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	store.Abandon(senderA, messageID)
	if _, err := store.Begin(senderB, messageID, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	store.Abandon(senderB, messageID)

	later := now.Add(2 * time.Minute)
	if _, err := store.Begin(senderA, "AQEBAQEBAQEBAQEBAQEBAQ", later.Add(time.Hour), later); err != nil {
		t.Fatalf("expired record was not pruned: %v", err)
	}
	if store.Count() != 2 {
		t.Fatalf("replay record count = %d, want 2", store.Count())
	}
}

func TestReplayRejectsInvalidIdentifiersAndSymlink(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_798_000_000, 0)
	if _, err := store.Begin("bad-device-id", "bad-message-id", now.Add(time.Minute), now); err == nil {
		t.Fatal("invalid identifiers were accepted")
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, fileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("replay store symlink was accepted")
	}
}
