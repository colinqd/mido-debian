package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

type fakeReceiver struct {
	messages []mailbox.InboundMessage
	next     mailbox.Cursor
	fetchErr error
	waitFn   func(context.Context) error
	fetches  int
}

func (f *fakeReceiver) Fetch(_ context.Context, _ mailbox.Cursor) ([]mailbox.InboundMessage, mailbox.Cursor, error) {
	f.fetches++
	return f.messages, f.next, f.fetchErr
}

func (f *fakeReceiver) Wait(ctx context.Context) error {
	if f.waitFn != nil {
		return f.waitFn(ctx)
	}
	return ctx.Err()
}

type fakeStore struct {
	cursor mailbox.Cursor
	saves  int
	err    error
}

func (f *fakeStore) Load() (mailbox.Cursor, error) {
	return f.cursor, nil
}

func (f *fakeStore) Save(cursor mailbox.Cursor) error {
	f.saves++
	if f.err != nil {
		return f.err
	}
	f.cursor = cursor
	return nil
}

func TestRunnerProcessesBatchThenPersistsCursor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	next := mailbox.Cursor{UIDValidity: 42, UID: 3}
	receiver := &fakeReceiver{
		messages: []mailbox.InboundMessage{{ProviderID: "uid:1"}, {ProviderID: "uid:3"}},
		next:     next,
		waitFn: func(context.Context) error {
			cancel()
			return context.Canceled
		},
	}
	store := &fakeStore{}
	var handled []string
	r := Runner{
		Receiver: receiver,
		Store:    store,
		Handler: HandlerFunc(func(_ context.Context, message mailbox.InboundMessage) error {
			handled = append(handled, message.ProviderID)
			return nil
		}),
	}
	if err := r.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if len(handled) != 2 || handled[0] != "uid:1" || handled[1] != "uid:3" {
		t.Fatalf("handled messages = %v", handled)
	}
	if store.saves != 1 || store.cursor != next {
		t.Fatalf("checkpoint not persisted after batch: saves=%d cursor=%+v", store.saves, store.cursor)
	}
}

func TestRunnerDoesNotAdvanceCursorWhenHandlerFails(t *testing.T) {
	next := mailbox.Cursor{UIDValidity: 42, UID: 3}
	receiver := &fakeReceiver{
		messages: []mailbox.InboundMessage{{ProviderID: "uid:1"}, {ProviderID: "uid:3"}},
		next:     next,
	}
	store := &fakeStore{}
	handlerErr := errors.New("signature check failed")
	r := Runner{
		Receiver: receiver,
		Store:    store,
		Handler: HandlerFunc(func(_ context.Context, message mailbox.InboundMessage) error {
			if message.ProviderID == "uid:3" {
				return handlerErr
			}
			return nil
		}),
	}
	err := r.Run(context.Background())
	if !errors.Is(err, handlerErr) {
		t.Fatalf("Run error = %v, want handler error", err)
	}
	if store.saves != 0 || store.cursor != (mailbox.Cursor{}) {
		t.Fatalf("checkpoint advanced after handler failure: %+v", store.cursor)
	}
}

func TestRunnerRetriesFetchErrorsWithCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	receiver := &fakeReceiver{fetchErr: errors.New("temporary mailbox error")}
	r := Runner{
		Receiver: receiver,
		Store:    &fakeStore{},
		Handler:  HandlerFunc(func(context.Context, mailbox.InboundMessage) error { return nil }),
		RetryMin: 5 * time.Millisecond,
		RetryMax: 10 * time.Millisecond,
	}
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()
	err := r.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}
