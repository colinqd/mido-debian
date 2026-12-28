// Package ercphandler authenticates inbound ERCP envelopes before dispatch.
package ercphandler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox"
)

type PeerStore interface {
	GetTrusted(deviceID string) (identity.PublicBundle, error)
}

type ReplayGuard interface {
	Begin(senderDeviceID, messageID string, expiresAt, now time.Time) (bool, error)
	Complete(senderDeviceID, messageID string) error
	Abandon(senderDeviceID, messageID string)
}

// PayloadProcessor must be idempotent by opened.Header.SenderDeviceID and
// opened.Header.MessageID. A crash after the side effect but before replay
// completion can cause the same authenticated message to be retried.
type PayloadProcessor interface {
	Process(context.Context, ercp.OpenedMessage) error
}

type ProcessorFunc func(context.Context, ercp.OpenedMessage) error

func (f ProcessorFunc) Process(ctx context.Context, message ercp.OpenedMessage) error {
	return f(ctx, message)
}

type Handler struct {
	Local     *identity.Identity
	Peers     PeerStore
	Replay    ReplayGuard
	Processor PayloadProcessor
	Clock     func() time.Time
}

// Handle ignores the RFC 5322 From header. Identity is derived from the signed
// envelope and checked against a locally approved public-key bundle.
func (h *Handler) Handle(ctx context.Context, inbound mailbox.InboundMessage) error {
	if h == nil || h.Local == nil || h.Peers == nil || h.Replay == nil || h.Processor == nil {
		return errors.New("ERCP handler requires identity, trust store, replay guard, and processor")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The untrusted header is only a lookup hint; ercp.Open verifies its signature.
	header, err := ercp.InspectHeader(inbound.Body)
	if err != nil {
		return err
	}
	peer, err := h.Peers.GetTrusted(header.SenderDeviceID)
	if err != nil {
		return ercp.ErrUntrustedPeer
	}

	now := time.Now()
	if h.Clock != nil {
		now = h.Clock()
	}
	opened, err := ercp.Open(h.Local, peer, inbound.Body, now)
	if err != nil {
		return err
	}

	senderID := opened.Header.SenderDeviceID
	messageID := opened.Header.MessageID
	process, err := h.Replay.Begin(senderID, messageID, time.Unix(opened.Header.ExpiresAt, 0), now)
	if err != nil {
		return fmt.Errorf("reserve ERCP message for replay protection: %w", err)
	}
	if !process {
		return nil
	}
	if err := ctx.Err(); err != nil {
		h.Replay.Abandon(senderID, messageID)
		return err
	}

	if err := h.Processor.Process(ctx, opened); err != nil {
		h.Replay.Abandon(senderID, messageID)
		return fmt.Errorf("process authenticated ERCP payload: %w", err)
	}
	if err := h.Replay.Complete(senderID, messageID); err != nil {
		h.Replay.Abandon(senderID, messageID)
		return fmt.Errorf("complete ERCP replay reservation: %w", err)
	}
	return nil
}

var _ interface {
	Handle(context.Context, mailbox.InboundMessage) error
} = (*Handler)(nil)
