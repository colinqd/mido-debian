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
	Trusted(deviceID string) (identity.PublicBundle, bool)
}

type ReplayGuard interface {
	Begin(senderDeviceID, messageID string, expiresAt, now time.Time) (bool, error)
	Complete(senderDeviceID, messageID string) error
	Abandon(senderDeviceID, messageID string)
}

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

// Handle implements mailbox.runner.Handler. The RFC 5322 From header is
// intentionally ignored; identity is taken from the signed envelope only
// after it is checked against a locally approved peer bundle.
func (h *Handler) Handle(ctx context.Context, inbound mailbox.InboundMessage) error {
	if h == nil || h.Local == nil || h.Peers == nil || h.Replay == nil || h.Processor == nil {
		return errors.New("ERCP handler requires local identity, peer store, replay guard, and processor")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// This header is an untrusted routing hint used only to select a candidate
	// public key. Open verifies the signature before any payload is dispatched.
	header, err := ercp.InspectHeader(inbound.Body)
	if err != nil {
		return err
	}
	peer, ok := h.Peers.Trusted(header.SenderDeviceID)
	if !ok {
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
		// A completed duplicate is an acknowledged no-op. This allows the
		// mailbox UID cursor to advance without repeating the side effect.
		return nil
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
