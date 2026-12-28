// Package outbound seals ERCP messages and places them in the durable SMTP outbox.
package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
	"github.com/colinqd/mido-debian/internal/mailbox"
	"github.com/colinqd/mido-debian/internal/mailbox/outbox"
)

type Queue interface {
	Enqueue(string, mailbox.OutboundMessage, time.Time) error
}

func EnqueueEnvelope(ctx context.Context, queue Queue, sender *identity.Identity, recipient identity.PublicBundle, recipientAddress, messageType string, payload any, now time.Time, lifetime time.Duration) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if queue == nil || sender == nil || recipientAddress == "" || now.IsZero() {
		return "", errors.New("outbound ERCP queue, identities, address and timestamp are required")
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode outbound ERCP payload: %w", err)
	}
	envelope, err := ercp.Seal(sender, recipient, messageType, rawPayload, now, lifetime)
	if err != nil {
		return "", fmt.Errorf("seal outbound ERCP envelope: %w", err)
	}
	header, err := ercp.InspectHeader(envelope)
	if err != nil {
		return "", fmt.Errorf("inspect newly sealed ERCP envelope: %w", err)
	}
	message := mailbox.OutboundMessage{
		To:          recipientAddress,
		ContentType: "application/vnd.mido.ercp+json",
		Subject:     "MIDO-ERCP-v1-" + messageType,
		Body:        envelope,
	}
	if err := queue.Enqueue(header.MessageID, message, now); err != nil {
		return "", fmt.Errorf("enqueue sealed ERCP envelope: %w", err)
	}
	return header.MessageID, nil
}

var _ Queue = (*outbox.Queue)(nil)
