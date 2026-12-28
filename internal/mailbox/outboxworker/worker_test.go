package outboxworker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/mailbox"
	"github.com/colinqd/mido-debian/internal/mailbox/outbox"
)

type fakeSender struct {
	messages []mailbox.OutboundMessage
	err      error
}

func (s *fakeSender) Send(_ context.Context, message mailbox.OutboundMessage) error {
	s.messages = append(s.messages, message)
	return s.err
}

func TestWorkerMarksAcceptedMessageSent(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	queue, err := outbox.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "AAAAAAAAAAAAAAAAAAAAAA"
	body := []byte(fmt.Sprintf(`{"protocol":"mido-ercp","version":1,"message_id":%q}`, id))
	message := mailbox.OutboundMessage{To: "peer@example.invalid", ContentType: "application/vnd.mido.ercp+json", Subject: "mido", Body: body}
	if err := queue.Enqueue(id, message, now); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	worker := Worker{Queue: queue, Sender: sender, Clock: func() time.Time { return now }}
	processed, err := worker.RunOnce(context.Background())
	if err != nil || !processed || len(sender.messages) != 1 {
		t.Fatalf("RunOnce = %v, %v, sends=%d", processed, err, len(sender.messages))
	}
	item, ok := queue.Get(id)
	if !ok || item.Status != outbox.Sent {
		t.Fatalf("outbox status = %+v", item)
	}
}

func TestWorkerSchedulesRetryAfterSendFailure(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	queue, err := outbox.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "AQAAAAAAAAAAAAAAAAAAAA"
	message := mailbox.OutboundMessage{To: "peer@example.invalid", ContentType: "application/vnd.mido.ercp+json", Subject: "mido", Body: []byte(fmt.Sprintf(`{"protocol":"mido-ercp","version":1,"message_id":%q}`, id))}
	if err := queue.Enqueue(id, message, now); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{err: errors.New("temporary SMTP failure")}
	worker := Worker{Queue: queue, Sender: sender, Clock: func() time.Time { return now }}
	processed, err := worker.RunOnce(context.Background())
	if !processed || err == nil {
		t.Fatalf("RunOnce = %v, %v, want send error", processed, err)
	}
	item, ok := queue.Get(id)
	if !ok || item.Status != outbox.Pending || item.NextAttemptAt <= now.Unix() {
		t.Fatalf("retry was not scheduled: %+v", item)
	}
}

func TestWorkerHonorsCancellationBeforeClaim(t *testing.T) {
	queue, err := outbox.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker := Worker{Queue: queue, Sender: &fakeSender{}}
	if _, err := worker.RunOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce error = %v", err)
	}
}
