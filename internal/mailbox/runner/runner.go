// Package runner provides at-least-once mailbox receive orchestration.
package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

type CheckpointStore interface {
	Load() (mailbox.Cursor, error)
	Save(mailbox.Cursor) error
}

type Handler interface {
	Handle(context.Context, mailbox.InboundMessage) error
}

type HandlerFunc func(context.Context, mailbox.InboundMessage) error

func (f HandlerFunc) Handle(ctx context.Context, message mailbox.InboundMessage) error {
	return f(ctx, message)
}

type Runner struct {
	Receiver  mailbox.Receiver
	Store     CheckpointStore
	Handler   Handler
	RetryMin  time.Duration
	RetryMax  time.Duration
}

func (r *Runner) Run(ctx context.Context) error {
	if r.Receiver == nil || r.Store == nil || r.Handler == nil {
		return errors.New("mailbox runner requires receiver, checkpoint store, and handler")
	}
	minDelay := r.RetryMin
	if minDelay <= 0 {
		minDelay = time.Second
	}
	maxDelay := r.RetryMax
	if maxDelay < minDelay {
		maxDelay = 30 * time.Second
	}
	cursor, err := r.Store.Load()
	if err != nil {
		return fmt.Errorf("load mailbox checkpoint: %w", err)
	}

	delay := minDelay
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		messages, next, err := r.Receiver.Fetch(ctx, cursor)
		if err != nil {
			if err := sleep(ctx, delay); err != nil {
				return err
			}
			delay = nextDelay(delay, maxDelay)
			continue
		}
		delay = minDelay

		for i, message := range messages {
			if err := r.Handler.Handle(ctx, message); err != nil {
				// The checkpoint is deliberately not advanced. Delivery is
				// at-least-once; handlers must deduplicate by ERCP message_id.
				return fmt.Errorf("handle inbound mailbox message %d: %w", i, err)
			}
		}
		if next != cursor {
			if err := r.Store.Save(next); err != nil {
				return fmt.Errorf("save mailbox checkpoint: %w", err)
			}
			cursor = next
		}

		if err := r.Receiver.Wait(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := sleep(ctx, delay); err != nil {
				return err
			}
			delay = nextDelay(delay, maxDelay)
		}
	}
}

func nextDelay(current, maximum time.Duration) time.Duration {
	if current >= maximum/2 {
		return maximum
	}
	return current * 2
}

func sleep(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
