package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox"
	"github.com/colinqd/mido-debian/internal/mailbox/ercphandler"
	"github.com/colinqd/mido-debian/internal/replay"
	"github.com/colinqd/mido-debian/internal/trust"
)

func newRunnerFixture(t *testing.T, stateDir string, now time.Time, processor ercphandler.PayloadProcessor) (mailbox.InboundMessage, *ercphandler.Handler) {
	t.Helper()
	local, err := identity.LoadOrCreate(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	peers, err := trust.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	bundle := peer.PublicBundle()
	fingerprint, err := peers.ImportPending(bundle, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := peers.Approve(bundle.DeviceID, fingerprint, now.Add(time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	replayStore, err := replay.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := ercp.Seal(
		peer,
		local.PublicBundle(),
		"presence",
		[]byte("{\"state\":\"online\"}"),
		now,
		10*time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	handler := &ercphandler.Handler{
		Local:     local,
		Peers:     peers,
		Replay:    replayStore,
		Processor: processor,
		Clock:     func() time.Time { return now.Add(2 * time.Second) },
	}
	return mailbox.InboundMessage{
		ProviderID: "test-mailbox:uid:1",
		From:       "forged@example.invalid",
		Body:       body,
	}, handler
}

func reopenRunnerHandler(t *testing.T, stateDir string, now time.Time, processor ercphandler.PayloadProcessor) *ercphandler.Handler {
	t.Helper()
	local, err := identity.Load(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	peers, err := trust.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	replayStore, err := replay.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	return &ercphandler.Handler{
		Local:     local,
		Peers:     peers,
		Replay:    replayStore,
		Processor: processor,
		Clock:     func() time.Time { return now.Add(2 * time.Second) },
	}
}

func TestAuthenticatedRunnerDeduplicatesRepeatedMailboxDelivery(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	processed := 0
	stateDir := t.TempDir()
	inbound, handler := newRunnerFixture(
		t,
		stateDir,
		now,
		ercphandler.ProcessorFunc(func(_ context.Context, message ercp.OpenedMessage) error {
			processed++
			if message.Header.SenderDeviceID == "" {
				t.Fatal("authenticated sender ID is empty")
			}
			return nil
		}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waits := 0
	next := mailbox.Cursor{UIDValidity: 7, UID: 1}
	receiver := &fakeReceiver{
		messages: []mailbox.InboundMessage{inbound},
		next:     next,
		waitFn: func(ctx context.Context) error {
			waits++
			if waits == 2 {
				cancel()
				return ctx.Err()
			}
			return nil
		},
	}
	checkpoint := &fakeStore{}
	worker := Runner{
		Receiver: receiver,
		Store:    checkpoint,
		Handler:  handler,
	}
	if err := worker.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if receiver.fetches != 2 {
		t.Fatalf("Fetch calls = %d, want 2", receiver.fetches)
	}
	if processed != 1 {
		t.Fatalf("processor calls = %d, want 1 despite repeated mail", processed)
	}
	if checkpoint.saves != 1 || checkpoint.cursor != next {
		t.Fatalf("checkpoint saves=%d cursor=%+v, want 1 and %+v", checkpoint.saves, checkpoint.cursor, next)
	}
}

func TestAuthenticatedRunnerDoesNotAdvanceCursorOnFailureAndResumesAfterRestart(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	attempts := 0
	inbound, firstHandler := newRunnerFixture(
		t,
		stateDir,
		now,
		ercphandler.ProcessorFunc(func(context.Context, ercp.OpenedMessage) error {
			attempts++
			return errors.New("temporary action failure")
		}),
	)
	next := mailbox.Cursor{UIDValidity: 9, UID: 4}
	firstCheckpoint := &fakeStore{}
	firstReceiver := &fakeReceiver{
		messages: []mailbox.InboundMessage{inbound},
		next:     next,
	}
	firstWorker := Runner{
		Receiver: firstReceiver,
		Store:    firstCheckpoint,
		Handler:  firstHandler,
	}
	if err := firstWorker.Run(context.Background()); err == nil {
		t.Fatal("expected processor failure to stop the receive loop")
	}
	if firstCheckpoint.saves != 0 || firstCheckpoint.cursor != (mailbox.Cursor{}) {
		t.Fatalf("cursor advanced after processor failure: saves=%d cursor=%+v", firstCheckpoint.saves, firstCheckpoint.cursor)
	}
	if attempts != 1 {
		t.Fatalf("first processor calls=%d, want 1", attempts)
	}

	// Simulate a process restart: reload the same local identity, trust store
	// and durable pending replay reservation before retrying the same mailbox UID.
	retried := 0
	secondHandler := reopenRunnerHandler(
		t,
		stateDir,
		now,
		ercphandler.ProcessorFunc(func(context.Context, ercp.OpenedMessage) error {
			retried++
			return nil
		}),
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	secondReceiver := &fakeReceiver{
		messages: []mailbox.InboundMessage{inbound},
		next:     next,
		waitFn: func(ctx context.Context) error {
			cancel()
			return ctx.Err()
		},
	}
	secondCheckpoint := &fakeStore{}
	secondWorker := Runner{
		Receiver: secondReceiver,
		Store:    secondCheckpoint,
		Handler:  secondHandler,
	}
	if err := secondWorker.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("retry Run error=%v, want context.Canceled", err)
	}
	if retried != 1 {
		t.Fatalf("retry processor calls=%d, want 1", retried)
	}
	if secondCheckpoint.saves != 1 || secondCheckpoint.cursor != next {
		t.Fatalf("retry did not advance checkpoint: saves=%d cursor=%+v", secondCheckpoint.saves, secondCheckpoint.cursor)
	}
}
