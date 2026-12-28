package ercp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/identity"
)

func newPair(t *testing.T) (*identity.Identity, *identity.Identity) {
	t.Helper()
	sender, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return sender, recipient
}

func TestSealOpenSignedEncryptedEnvelope(t *testing.T) {
	sender, recipient := newPair(t)
	now := time.Unix(1_798_000_000, 0)
	payload := []byte("{\"service_id\":\"ssh\",\"request_id\":\"r-1\",\"action\":\"open\"}")
	encoded, err := Seal(sender, recipient.PublicBundle(), "session-request", payload, now, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := Open(recipient, sender.PublicBundle(), encoded, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if opened.Header.Protocol != Protocol || opened.Header.Version != Version ||
		opened.Header.MessageType != "session-request" {
		t.Fatalf("unexpected header: %+v", opened.Header)
	}
	if !strings.Contains(string(opened.Payload), "\"service_id\":\"ssh\"") ||
		!strings.Contains(string(opened.Payload), "\"action\":\"open\"") {
		t.Fatalf("unexpected plaintext: %s", opened.Payload)
	}
	if strings.Contains(string(encoded), "service_id") || strings.Contains(string(encoded), "action") {
		t.Fatal("plaintext payload leaked into outer envelope")
	}
}

func TestOpenRejectsUntrustedSenderAndTampering(t *testing.T) {
	sender, recipient := newPair(t)
	other, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_798_000_000, 0)
	encoded, err := Seal(sender, recipient.PublicBundle(), "presence", []byte("{\"state\":\"online\"}"), now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(recipient, other.PublicBundle(), encoded, now); !errors.Is(err, ErrUntrustedPeer) {
		t.Fatalf("untrusted sender error = %v", err)
	}

	var envelope map[string]any
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["message_type"] = "session-request"
	tampered, _ := json.Marshal(envelope)
	if _, err := Open(recipient, sender.PublicBundle(), tampered, now); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("tampered metadata error = %v", err)
	}

	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	ciphertext, _ := base64.RawURLEncoding.DecodeString(envelope["ciphertext"].(string))
	ciphertext[0] ^= 0x80
	envelope["ciphertext"] = base64.RawURLEncoding.EncodeToString(ciphertext)
	tampered, _ = json.Marshal(envelope)
	if _, err := Open(recipient, sender.PublicBundle(), tampered, now); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("tampered ciphertext error = %v", err)
	}
}

func TestOpenRejectsWrongRecipientAndDuplicateJSONKey(t *testing.T) {
	sender, recipient := newPair(t)
	other, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_798_000_000, 0)
	encoded, err := Seal(sender, recipient.PublicBundle(), "presence", []byte("{\"state\":\"online\"}"), now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(other, sender.PublicBundle(), encoded, now); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("wrong recipient error = %v", err)
	}
	duplicate := strings.Replace(string(encoded), "\"protocol\":\"mido-ercp\"", "\"protocol\":\"mido-ercp\",\"protocol\":\"mido-ercp\"", 1)
	if _, err := Open(recipient, sender.PublicBundle(), []byte(duplicate), now); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("duplicate JSON key error = %v", err)
	}
}

func TestSealOpenEnforcesExpiryAndLifetime(t *testing.T) {
	sender, recipient := newPair(t)
	now := time.Unix(1_798_000_000, 0)
	if _, err := Seal(sender, recipient.PublicBundle(), "offer", []byte("{\"sdp\":\"test\"}"), now, 6*time.Minute); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("oversized offer lifetime error = %v", err)
	}
	encoded, err := Seal(sender, recipient.PublicBundle(), "offer", []byte("{\"sdp\":\"test\"}"), now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(recipient, sender.PublicBundle(), encoded, now.Add(2*time.Minute)); !errors.Is(err, ErrExpiredMessage) {
		t.Fatalf("expired message error = %v", err)
	}
	if _, err := Open(recipient, sender.PublicBundle(), encoded, now.Add(-6*time.Minute)); !errors.Is(err, ErrExpiredMessage) {
		t.Fatalf("future message error = %v", err)
	}
}

func TestSealRejectsMalformedAndNonObjectPayload(t *testing.T) {
	sender, recipient := newPair(t)
	now := time.Unix(1_798_000_000, 0)
	for _, payload := range [][]byte{[]byte("not-json"), []byte("[1,2,3]"), []byte("null"), []byte("{\"k\":1,\"k\":2}")} {
		if _, err := Seal(sender, recipient.PublicBundle(), "presence", payload, now, time.Minute); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("payload %q error = %v", payload, err)
		}
	}
}

func TestEnvelopeRejectsUnknownFields(t *testing.T) {
	sender, recipient := newPair(t)
	now := time.Unix(1_798_000_000, 0)
	encoded, err := Seal(sender, recipient.PublicBundle(), "status", []byte("{\"state\":\"ok\"}"), now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["unexpected"] = true
	encoded, _ = json.Marshal(envelope)
	if _, err := Open(recipient, sender.PublicBundle(), encoded, now); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("unknown field error = %v", err)
	}
}


func TestInspectHeaderIsOnlyAnUntrustedLookupHint(t *testing.T) {
	sender, recipient := newPair(t)
	now := time.Unix(1_798_000_000, 0)
	encoded, err := Seal(sender, recipient.PublicBundle(), "presence", []byte("{\"state\":\"online\"}"), now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	header, err := InspectHeader(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if header.SenderDeviceID != sender.PublicBundle().DeviceID ||
		header.RecipientDeviceID != recipient.PublicBundle().DeviceID {
		t.Fatalf("InspectHeader returned unexpected routing hint: %+v", header)
	}

	var envelope map[string]any
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["unexpected"] = true
	unknown, _ := json.Marshal(envelope)
	if _, err := InspectHeader(unknown); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("unknown header field error = %v", err)
	}
}
