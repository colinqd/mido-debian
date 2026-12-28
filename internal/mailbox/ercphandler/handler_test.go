package ercphandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox"
	"github.com/colinqd/mido-debian/internal/replay"
	"github.com/colinqd/mido-debian/internal/trust"
)

func setupHandler(t *testing.T, processor PayloadProcessor) (*Handler, *identity.Identity, *identity.Identity, time.Time) {
	t.Helper()
	local, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	peerIdentity, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_798_000_000, 0)

	peers, err := trust.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundle := peerIdentity.PublicBundle()
	if err := peers.AddPending(bundle, now); err != nil {
		t.Fatal(err)
	}
	if err := peers.Approve(bundle.DeviceID, bundle.SigningKeyID, bundle.HPKEKeyID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	replayStore, err := replay.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	return &Handler{
		Local:     local,
		Peers:     peers,
		Replay:    replayStore,
		Processor: processor,
		Clock:     func() time.Time { return now.Add(2 * time.Second) },
	}, local, peerIdentity, now
}

func TestHandlerVerifiesPeerAndIgnoresMailFromHeader(t *testing.T) {
	processed := 0
	processor := ProcessorFunc(func(_ context.Context, message ercp.OpenedMessage) error {
		processed++
		if message.Header.MessageType != "session-request" {
			t.Fatalf("message type = %q", message.Header.MessageType)
		}
		if !strings.Contains(string(message.Payload), "request_id") {
			t.Fatalf("unexpected authenticated payload: %s", message.Payload)
		}
		return nil
	})
	handler, local, peer, now := setupHandler(t, processor)
	body, err := ercp.Seal(
		peer, local.PublicBundle(), "session-request",
		[]byte("{\"request_id\":\"r-1\",\"service_id\":\"ssh-admin\"}"),
		now, 5*time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	inbound := mailbox.InboundMessage{
		ProviderID: "imap:1:1",
		From:       "forged-attacker@example.invalid",
		Body:       body,
	}

	if err := handler.Handle(context.Background(), inbound); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatalf("processor calls = %d, want 1", processed)
	}
	// Re-delivery with the same signed message ID must be a no-op even though
	// the email transport presents it again.
	if err := handler.Handle(context.Background(), inbound); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatalf("duplicate message was dispatched again; calls=%d", processed)
	}
}

func TestHandlerRejectsPendingOrUnknownPeerBeforeProcessor(t *testing.T) {
	processed := 0
	handler, local, peer, now := setupHandler(t, ProcessorFunc(func(context.Context, ercp.OpenedMessage) error {
		processed++
		return nil
	}))
	_ = handler
	_ = local
	_ = now

	unknown, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	body, err := ercp.Seal(
		unknown, peer.PublicBundle(), "presence", []byte("{\"state\":\"online\"}"),
		time.Unix(1_798_000_000, 0), time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	// The recipient is intentionally wrong as well: trust rejection must
	// happen before any processor invocation.
	if err := handler.Handle(context.Background(), mailbox.InboundMessage{Body: body}); !errors.Is(err, ercp.ErrUntrustedPeer) {
		t.Fatalf("untrusted peer error = %v", err)
	}
	if processed != 0 {
		t.Fatalf("untrusted message reached processor %d times", processed)
	}
}

func TestHandlerLeavesPendingReservationForSafeRetry(t *testing.T) {
	calls := 0
	processor := ProcessorFunc(func(context.Context, ercp.OpenedMessage) error {
		calls++
		if calls == 1 {
			return errors.New("temporary local processor failure")
		}
		return nil
	})
	handler, local, peer, now := setupHandler(t, processor)
	body, err := ercp.Seal(
		peer, local.PublicBundle(), "presence", []byte("{\"state\":\"online\"}"),
		now, time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	inbound := mailbox.InboundMessage{Body: body}
	if err := handler.Handle(context.Background(), inbound); err == nil {
		t.Fatal("expected first processing attempt to fail")
	}
	if err := handler.Handle(context.Background(), inbound); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("processor calls = %d, want 2 (retry of pending reservation)", calls)
	}
}

func TestHandlerRejectsMalformedEnvelope(t *testing.T) {
	handler := &Handler{
		Local: identityMustGenerate(t),
		Peers: emptyPeerStore{},
		Replay: emptyReplayGuard{},
		Processor: ProcessorFunc(func(context.Context, ercp.OpenedMessage) error {
			t.Fatal("processor must not run for malformed envelope")
			return nil
		}),
	}
	if err := handler.Handle(context.Background(), mailbox.InboundMessage{Body: []byte("{not-json")}); !errors.Is(err, ercp.ErrInvalidEnvelope) {
		t.Fatalf("malformed envelope error = %v", err)
	}
}

func identityMustGenerate(t *testing.T) *identity.Identity {
	t.Helper()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type emptyPeerStore struct{}

func (emptyPeerStore) Trusted(string) (identity.PublicBundle, bool) {
	return identity.PublicBundle{}, false
}

type emptyReplayGuard struct{}

func (emptyReplayGuard) Begin(string, string, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (emptyReplayGuard) Complete(string, string) error { return nil }
func (emptyReplayGuard) Abandon(string, string)         {}
