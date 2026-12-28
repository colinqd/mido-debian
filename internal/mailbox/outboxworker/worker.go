// Package outboxworker delivers durable outbox entries through a mailbox sender.
package outboxworker

import (
	"context"
	"errors"
	"time"

	"github.com/colinqd/mido-debian/internal/mailbox"
	"github.com/colinqd/mido-debian/internal/mailbox/outbox"
)

type Worker struct {
	Queue    *outbox.Queue
	Sender   mailbox.Sender
	Interval time.Duration
	Clock    func() time.Time
	OnError  func(error)
}

func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	if w == nil || w.Queue == nil || w.Sender == nil {
		return false, errors.New("outbox worker requires queue and sender")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	if w.Clock != nil {
		now = w.Clock().UTC()
	}
	item, ok, err := w.Queue.ClaimNext(now)
	if err != nil || !ok {
		return ok, err
	}
	if err := w.Sender.Send(ctx, item.Message); err != nil {
		retryAt := time.Now().UTC()
		if w.Clock != nil {
			retryAt = w.Clock().UTC()
		}
		if retryErr := w.Queue.Retry(item.ID, retryAt); retryErr != nil {
			return true, errors.Join(err, retryErr)
		}
		return true, err
	}
	sentAt := time.Now().UTC()
	if w.Clock != nil {
		sentAt = w.Clock().UTC()
	}
	if err := w.Queue.MarkSent(item.ID, sentAt); err != nil {
		return true, err
	}
	return true, nil
}

func (w *Worker) Run(ctx context.Context) error {
	if w == nil || w.Queue == nil || w.Sender == nil {
		return errors.New("outbox worker requires queue and sender")
	}
	interval := w.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.RunOnce(ctx); err != nil && w.OnError != nil {
			w.OnError(err)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
