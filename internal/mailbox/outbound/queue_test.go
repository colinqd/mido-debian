package outbound

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox/outbox"
)

func TestEnqueueEnvelopeSealsForTrustedPeerAndPersists(t *testing.T) {
	local, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	remote, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	queue, err := outbox.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	bootID := base64.RawURLEncoding.EncodeToString([]byte("boot-id-12345678"))
	payload := map[string]any{
		"status":       "online",
		"capabilities": []string{"webrtc-datachannel"},
		"boot_id":      bootID,
	}
	messageID, err := EnqueueEnvelope(context.Background(), queue, local, remote.PublicBundle(), "peer@example.invalid", "presence", payload, now, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := queue.Get(messageID)
	if !ok || item.Status != outbox.Pending {
		t.Fatalf("outbox item = %+v, ok=%v", item, ok)
	}
	header, err := ercp.InspectHeader(item.Message.Body)
	if err != nil || header.MessageID != messageID || header.SenderDeviceID != local.PublicBundle().DeviceID {
		t.Fatalf("sealed envelope header = %+v, err=%v", header, err)
	}
	opened, err := ercp.Open(remote, local.PublicBundle(), item.Message.Body, now)
	if err != nil {
		t.Fatalf("recipient could not authenticate and decrypt queued envelope: %v", err)
	}
	if opened.Header.MessageType != "presence" || string(opened.Payload) == "" {
		t.Fatalf("opened message = %+v", opened)
	}
}

func TestEnqueueEnvelopeHonorsCancellationAndValidation(t *testing.T) {
	local, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	remote, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	queue, err := outbox.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := EnqueueEnvelope(ctx, queue, local, remote.PublicBundle(), "peer@example.invalid", "presence", map[string]string{"status": "online"}, time.Now(), time.Minute); err == nil {
		t.Fatal("ignored cancelled context")
	}
	if _, err := EnqueueEnvelope(context.Background(), queue, local, remote.PublicBundle(), "invalid recipient", "presence", map[string]string{"status": "online"}, time.Now(), time.Minute); err == nil {
		t.Fatal("accepted invalid recipient")
	}
}
