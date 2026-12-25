package mailbox

import (
	"context"
	"time"
)

// Cursor is an opaque provider position. IMAP implementations must use
// UIDVALIDITY + UID rather than volatile message sequence numbers.
type Cursor struct {
	UIDValidity uint32
	UID         uint32
}

type InboundMessage struct {
	ProviderID string
	From       string
	ReceivedAt time.Time
	Body       []byte
}

type OutboundMessage struct {
	To          string
	ContentType string
	Subject     string
	Body        []byte
}

type ProviderHealth struct {
	Connected   bool
	CanReceive  bool
	CanSend     bool
	LastError   string
	CheckedAt   time.Time
}

type Receiver interface {
	Wait(context.Context) error
	Fetch(context.Context, Cursor) ([]InboundMessage, Cursor, error)
}

type Sender interface {
	Send(context.Context, OutboundMessage) error
}

type Provider interface {
	Receiver
	Sender
	Health(context.Context) ProviderHealth
	Close() error
}
