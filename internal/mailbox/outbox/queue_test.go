package outbox

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

func testID(value byte) string {
	raw := make([]byte, 16)
	raw[0] = value
	return base64.RawURLEncoding.EncodeToString(raw)
}

func testMessage(id string) mailbox.OutboundMessage {
	return mailbox.OutboundMessage{
		To:          "peer@example.invalid",
		ContentType: "application/vnd.mido.ercp+json",
		Subject:     "mido-ercp-v1",
		Body:        []byte(fmt.Sprintf(`{"protocol":"mido-ercp","version":1,"message_id":%q,"ciphertext":"test-only"}`, id)),
	}
}

func TestQueueEnqueueClaimRetryAndSent(t *testing.T) {
	dir := t.TempDir()
	queue, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	id := testID(1)
	message := testMessage(id)
	if err := queue.Enqueue(id, message, now); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(id, message, now); err != nil {
		t.Fatalf("idempotent enqueue: %v", err)
	}
	conflict := message
	conflict.Subject = "different"
	if err := queue.Enqueue(id, conflict, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting enqueue error = %v", err)
	}
	claimed, ok, err := queue.ClaimNext(now)
	if err != nil || !ok || claimed.Status != Leased || claimed.Attempts != 1 {
		t.Fatalf("claim = %+v, %v, %v", claimed, ok, err)
	}
	if err := queue.Retry(id, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := queue.ClaimNext(now.Add(time.Second)); err != nil || ok {
		t.Fatalf("claimed before retry due: ok=%v err=%v", ok, err)
	}
	claimed, ok, err = queue.ClaimNext(now.Add(3 * time.Second))
	if err != nil || !ok || claimed.Attempts != 2 {
		t.Fatalf("second claim = %+v, %v, %v", claimed, ok, err)
	}
	if err := queue.MarkSent(id, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	item, ok := queue.Get(id)
	if !ok || item.Status != Sent || item.SentAt != now.Add(4*time.Second).Unix() {
		t.Fatalf("sent item = %+v, ok=%v", item, ok)
	}
	if _, ok, err := queue.ClaimNext(now.Add(time.Hour)); err != nil || ok {
		t.Fatalf("sent item was claimed again: ok=%v err=%v", ok, err)
	}
}

func TestQueuePersistsAndRecoversExpiredLease(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_800_000_100, 0)
	queue, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := testID(2)
	if err := queue.Enqueue(id, testMessage(id), now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := queue.ClaimNext(now); err != nil || !ok {
		t.Fatalf("initial claim: ok=%v err=%v", ok, err)
	}
	reloaded, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := reloaded.Get(id)
	if !ok || item.Status != Pending {
		t.Fatalf("crash recovery item = %+v ok=%v", item, ok)
	}
	if _, ok, err := reloaded.ClaimNext(now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("recovered item not claimable: ok=%v err=%v", ok, err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("outbox mode = %v", info.Mode().Perm())
	}
}

func TestQueueRejectsUnsafeOutboxAndInvalidMessage(t *testing.T) {
	dir := t.TempDir()
	queue, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	bad := testMessage(testID(3))
	bad.To = "attacker@example.invalid\r\nBcc: victim@example.invalid"
	if err := queue.Enqueue(testID(3), bad, time.Now()); err == nil {
		t.Fatal("accepted recipient header injection")
	}
	mismatch := testMessage(testID(4))
	if err := queue.Enqueue(testID(5), mismatch, time.Now()); err == nil {
		t.Fatal("accepted outbox key that differs from ERCP message_id")
	}
	path := filepath.Join(dir, fileName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("accepted outbox symlink")
	}
}

func TestQueuePrunesOnlyOldSentRecords(t *testing.T) {
	now := time.Unix(1_800_000_200, 0)
	queue, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldID, recentID := testID(6), testID(7)
	for _, id := range []string{oldID, recentID} {
		if err := queue.Enqueue(id, testMessage(id), now); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := queue.ClaimNext(now); err != nil || !ok {
			t.Fatalf("claim %s: ok=%v err=%v", id, ok, err)
		}
		if err := queue.MarkSent(id, now); err != nil {
			t.Fatal(err)
		}
	}
	oldItem, _ := queue.Get(oldID)
	oldItem.SentAt = now.Add(-48 * time.Hour).Unix()
	queue.mu.Lock()
	queue.items[oldID] = oldItem
	if err := queue.persistLocked(); err != nil {
		queue.mu.Unlock()
		t.Fatal(err)
	}
	queue.mu.Unlock()
	removed, err := queue.PruneSent(now.Add(-24 * time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("PruneSent = %d, %v", removed, err)
	}
	if _, ok := queue.Get(oldID); ok {
		t.Fatal("old sent item was retained")
	}
	if item, ok := queue.Get(recentID); !ok || item.Status != Sent {
		t.Fatal("recent sent item was removed")
	}
}
