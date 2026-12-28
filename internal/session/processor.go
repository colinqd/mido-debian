package session

import (
	"context"
	"errors"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
)

// CoordinatorProcessor adapts authenticated ERCP messages to the durable
// session coordinator. It deliberately performs no network or shell actions.
type CoordinatorProcessor struct {
	Coordinator *Coordinator
	Clock       func() time.Time
}

func NewCoordinatorProcessor(coordinator *Coordinator) (*CoordinatorProcessor, error) {
	if coordinator == nil {
		return nil, errors.New("coordinator processor requires a coordinator")
	}
	return &CoordinatorProcessor{Coordinator: coordinator}, nil
}

func (p *CoordinatorProcessor) Process(ctx context.Context, message ercp.OpenedMessage) error {
	if p == nil || p.Coordinator == nil {
		return errors.New("coordinator processor is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().UTC()
	if p.Clock != nil {
		now = p.Clock().UTC()
	}
	_, err := p.Coordinator.Apply(message, now)
	return err
}

var _ interface {
	Process(context.Context, ercp.OpenedMessage) error
} = (*CoordinatorProcessor)(nil)
