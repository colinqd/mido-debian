package replay

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/identity"
)

func testReplayIdentity(t *testing.T) (string, string) {
	t.Helper()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id.PublicBundle().DeviceID, "AAAAAAAAAAAAAAAAAAAAAA"
}

func TestBeginCompleteAndDuplicateAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := testReplayIdentity(t)
	now := time.Unix(1_798_000_000, 0)
	expiresAt := now.Add(time.Hour)

	process, err := store.Begin(sender, messageID, expiresAt, now)
	if err != nil || !process {
		t.Fatalf("first Begin = %v, %v", process, err)
	}
	if _, err := store.Begin(sender, messageID, expiresAt, now); !errors.Is(err, ErrAlreadyProcessing) {
		t.Fatalf("concurrent Begin error = %v", err)
	}
	if err := store.Complete(sender, messageID); err != nil {
		t.Fatal(err)
	}
	process, err = store.Begin(sender, messageID, expiresAt, now)
	if err != nil || process {
		t.Fatalf("completed duplicate Begin = %v, %v; want false,nil", process, err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	process, err = reopened.Begin(sender, messageID, expiresAt, now)
	if err != nil || process {
		t.Fatalf("restart duplicate Begin = %v, %v; want false,nil", process, err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("replay store permissions = %04o, want 0600", info.Mode().Perm())
	}
}

func TestPendingReservationCanResumeAfterRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := testReplayIdentity(t)
	now := time.Unix(1_798_000_000, 0)
	if process, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("first Begin = %v, %v", process, err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if process, err := reopened.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("pending reservation was not recoverable: %v, %v", process, err)
	}
	if err := reopened.Complete(sender, messageID); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonAllowsRetryButDoesNotForgetReservation(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sender, messageID := testReplayIdentity(t)
	now := time.Unix(1_798_000_000, 0)
	if _, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	store.Abandon(sender, messageID)
	if process, err := store.Begin(sender, messageID, now.Add(time.Hour), now); err != nil || !process {
		t.Fatalf("retry after Abandon = %v, %v", process, err)
	}
}

func TestReplayStorePrunesExpiredEntriesAndScopesBySender(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	senderA, messageID := testReplayIdentity(t)
	senderB, _ := testReplayIdentity(t)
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
	if _, err := store.Begin(senderA, messageID, later.Add(time.Hour), later); err != nil {
		t.Fatalf("expired reservation was not pruned: %v", err)
	}
}

func TestReplayStoreRejectsInvalidIDsAndSymlink(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_798_000_000, 0)
	if _, err := store.Begin("not-a-device-id", "bad", now.Add(time.Minute), now); err == nil {
		t.Fatal("expected invalid identifiers to be rejected")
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
		t.Fatal("expected replay store symlink to be rejected")
	}
}
