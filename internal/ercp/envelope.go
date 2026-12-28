// Package ercp implements the signed and encrypted ERCP v1 envelope.
package ercp

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/identity"
)

const (
	Protocol          = "mido-ercp"
	Version           = 1
	Suite             = "HPKE-v1-0x0020-0x0001-0x0001"
	MaxEnvelopeSize   = 1 << 20
	MaxPayloadSize    = 256 << 10
	MaxClockSkew      = 5 * time.Minute
	signatureDomain   = "MIDO-ERCP-SIGNATURE\x00v1\x00"
	recipientInfoBase = "MIDO-ERCP-HPKE\x00v1\x00"
)

var (
	ErrInvalidEnvelope = errors.New("invalid ERCP envelope")
	ErrUntrustedPeer   = errors.New("ERCP sender is not the configured trusted peer")
	ErrExpiredMessage  = errors.New("ERCP message is expired or outside the allowed clock window")
	ErrInvalidPayload  = errors.New("ERCP payload is invalid")
)

type Header struct {
	Protocol           string `json:"protocol"`
	Version            int    `json:"version"`
	MessageID          string `json:"message_id"`
	MessageType        string `json:"message_type"`
	SenderDeviceID     string `json:"sender_device_id"`
	RecipientDeviceID  string `json:"recipient_device_id"`
	SenderSigningKeyID string `json:"sender_signing_key_id"`
	RecipientHPKEKeyID string `json:"recipient_hpke_key_id"`
	CreatedAt          int64  `json:"created_at"`
	ExpiresAt          int64  `json:"expires_at"`
	Suite              string `json:"suite"`
	Enc                string `json:"enc"`
}

type Envelope struct {
	Header
	Ciphertext string `json:"ciphertext"`
	Signature  string `json:"signature"`
}

type signedEnvelope struct {
	Header
	Ciphertext string `json:"ciphertext"`
}

type OpenedMessage struct {
	Header  Header
	Payload []byte
}

func Seal(sender *identity.Identity, recipient identity.PublicBundle, messageType string, payload []byte, createdAt time.Time, lifetime time.Duration) ([]byte, error) {
	if sender == nil {
		return nil, fmt.Errorf("%w: sender identity is unavailable", ErrInvalidEnvelope)
	}
	if err := identity.ValidatePublicBundle(recipient); err != nil {
		return nil, fmt.Errorf("%w: recipient key bundle is invalid", ErrInvalidEnvelope)
	}
	if !validMessageType(messageType) {
		return nil, fmt.Errorf("%w: unsupported message type", ErrInvalidEnvelope)
	}
	if len(payload) == 0 || len(payload) > MaxPayloadSize {
		return nil, fmt.Errorf("%w: payload size is outside the allowed range", ErrInvalidPayload)
	}
	canonicalPayload, err := jcs.Transform(payload)
	if err != nil || len(canonicalPayload) == 0 || canonicalPayload[0] != '{' {
		return nil, fmt.Errorf("%w: payload must be a valid JSON object", ErrInvalidPayload)
	}
	maxLifetime := MaxLifetime(messageType)
	if lifetime <= 0 || lifetime > maxLifetime {
		return nil, fmt.Errorf("%w: message lifetime exceeds the type-specific limit", ErrInvalidEnvelope)
	}
	created := createdAt.UTC().Unix()
	expires := createdAt.Add(lifetime).UTC().Unix()
	if created <= 0 || expires <= created {
		return nil, fmt.Errorf("%w: invalid message timestamps", ErrInvalidEnvelope)
	}
	if lifetime < time.Second {
		return nil, fmt.Errorf("%w: lifetime must be at least one second", ErrInvalidEnvelope)
	}

	messageID := make([]byte, 16)
	if _, err := rand.Read(messageID); err != nil {
		return nil, fmt.Errorf("generate ERCP message ID: %w", err)
	}

	senderBundle := sender.PublicBundle()
	recipientHPKEBytes, err := base64.RawURLEncoding.DecodeString(recipient.HPKEPublicKey)
	if err != nil {
		return nil, fmt.Errorf("%w: recipient HPKE key is malformed", ErrInvalidEnvelope)
	}
	recipientPublicKey, err := hpke.DHKEM(ecdh.X25519()).NewPublicKey(recipientHPKEBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: recipient HPKE key is invalid", ErrInvalidEnvelope)
	}
	info := hpkeInfo(senderBundle.DeviceID, recipient.DeviceID)
	enc, senderContext, err := hpke.NewSender(
		recipientPublicKey,
		hpke.HKDFSHA256(),
		hpke.AES128GCM(),
		info,
	)
	if err != nil {
		return nil, fmt.Errorf("initialize ERCP HPKE sender: %w", err)
	}

	header := Header{
		Protocol:           Protocol,
		Version:            Version,
		MessageID:          base64.RawURLEncoding.EncodeToString(messageID),
		MessageType:        messageType,
		SenderDeviceID:     senderBundle.DeviceID,
		RecipientDeviceID:  recipient.DeviceID,
		SenderSigningKeyID: senderBundle.SigningKeyID,
		RecipientHPKEKeyID: recipient.HPKEKeyID,
		CreatedAt:          created,
		ExpiresAt:          expires,
		Suite:              Suite,
		Enc:                base64.RawURLEncoding.EncodeToString(enc),
	}
	aad, err := canonicalJSON(header)
	if err != nil {
		return nil, fmt.Errorf("canonicalize ERCP AAD: %w", err)
	}
	ciphertext, err := senderContext.Seal(aad, canonicalPayload)
	if err != nil {
		return nil, fmt.Errorf("encrypt ERCP payload: %w", err)
	}

	toSign := signedEnvelope{
		Header:     header,
		Ciphertext: base64.RawURLEncoding.EncodeToString(ciphertext),
	}
	signingInput, err := canonicalJSON(toSign)
	if err != nil {
		return nil, fmt.Errorf("canonicalize ERCP signature input: %w", err)
	}
	signingInput = append([]byte(signatureDomain), signingInput...)
	signature := sender.Sign(signingInput)
	if len(signature) != ed25519.SignatureSize {
		return nil, errors.New("ERCP sender signature could not be created")
	}

	envelope := Envelope{
		Header:     header,
		Ciphertext: toSign.Ciphertext,
		Signature:  base64.RawURLEncoding.EncodeToString(signature),
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode ERCP envelope: %w", err)
	}
	if len(encoded) > MaxEnvelopeSize {
		return nil, fmt.Errorf("%w: encoded envelope exceeds size limit", ErrInvalidEnvelope)
	}
	return encoded, nil
}

func Open(local *identity.Identity, trustedPeer identity.PublicBundle, encoded []byte, now time.Time) (OpenedMessage, error) {
	if local == nil {
		return OpenedMessage{}, fmt.Errorf("%w: local identity is unavailable", ErrInvalidEnvelope)
	}
	if len(encoded) == 0 || len(encoded) > MaxEnvelopeSize {
		return OpenedMessage{}, fmt.Errorf("%w: envelope size is outside the allowed range", ErrInvalidEnvelope)
	}
	if err := identity.ValidatePublicBundle(trustedPeer); err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: trusted peer bundle is invalid", ErrUntrustedPeer)
	}

	canonicalInput, err := jcs.Transform(encoded)
	if err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: invalid JSON or duplicate property", ErrInvalidEnvelope)
	}
	decoder := json.NewDecoder(strings.NewReader(string(canonicalInput)))
	decoder.DisallowUnknownFields()
	var envelope Envelope
	if err := decoder.Decode(&envelope); err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: envelope fields are invalid", ErrInvalidEnvelope)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return OpenedMessage{}, fmt.Errorf("%w: envelope contains trailing JSON", ErrInvalidEnvelope)
	}

	if envelope.Protocol != Protocol || envelope.Version != Version || envelope.Suite != Suite {
		return OpenedMessage{}, fmt.Errorf("%w: unsupported protocol version or cryptographic suite", ErrInvalidEnvelope)
	}
	if !validMessageType(envelope.MessageType) {
		return OpenedMessage{}, fmt.Errorf("%w: unsupported message type", ErrInvalidEnvelope)
	}
	messageID, err := base64.RawURLEncoding.DecodeString(envelope.MessageID)
	if err != nil || len(messageID) != 16 {
		return OpenedMessage{}, fmt.Errorf("%w: message ID must be 128 bits", ErrInvalidEnvelope)
	}

	localBundle := local.PublicBundle()
	if envelope.SenderDeviceID != trustedPeer.DeviceID ||
		envelope.SenderSigningKeyID != trustedPeer.SigningKeyID {
		return OpenedMessage{}, ErrUntrustedPeer
	}
	if envelope.RecipientDeviceID != localBundle.DeviceID ||
		envelope.RecipientHPKEKeyID != localBundle.HPKEKeyID {
		return OpenedMessage{}, fmt.Errorf("%w: recipient identity mismatch", ErrInvalidEnvelope)
	}

	created := time.Unix(envelope.CreatedAt, 0)
	expires := time.Unix(envelope.ExpiresAt, 0)
	if envelope.CreatedAt <= 0 || envelope.ExpiresAt <= envelope.CreatedAt ||
		created.After(now.Add(MaxClockSkew)) || !expires.After(now) ||
		expires.Sub(created) > MaxLifetime(envelope.MessageType) {
		return OpenedMessage{}, ErrExpiredMessage
	}

	signature, err := base64.RawURLEncoding.DecodeString(envelope.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return OpenedMessage{}, fmt.Errorf("%w: signature is malformed", ErrInvalidEnvelope)
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(envelope.Ciphertext)
	if err != nil || len(ciphertext) < 16 || len(ciphertext) > MaxPayloadSize+16 {
		return OpenedMessage{}, fmt.Errorf("%w: ciphertext size is invalid", ErrInvalidEnvelope)
	}
	enc, err := base64.RawURLEncoding.DecodeString(envelope.Enc)
	if err != nil || len(enc) != 32 {
		return OpenedMessage{}, fmt.Errorf("%w: HPKE encapsulated key is invalid", ErrInvalidEnvelope)
	}

	toSign := signedEnvelope{
		Header:     envelope.Header,
		Ciphertext: envelope.Ciphertext,
	}
	signingInput, err := canonicalJSON(toSign)
	if err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: signature input cannot be canonicalized", ErrInvalidEnvelope)
	}
	signingInput = append([]byte(signatureDomain), signingInput...)
	if !identity.VerifySignature(trustedPeer, signingInput, signature) {
		return OpenedMessage{}, fmt.Errorf("%w: signature verification failed", ErrInvalidEnvelope)
	}

	aad, err := canonicalJSON(envelope.Header)
	if err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: AAD cannot be canonicalized", ErrInvalidEnvelope)
	}
	recipient, err := local.NewHPKERecipient(enc, hpkeInfo(envelope.SenderDeviceID, envelope.RecipientDeviceID))
	if err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: HPKE recipient setup failed", ErrInvalidEnvelope)
	}
	plaintext, err := recipient.Open(aad, ciphertext)
	if err != nil {
		return OpenedMessage{}, fmt.Errorf("%w: authenticated decryption failed", ErrInvalidEnvelope)
	}
	canonicalPayload, err := jcs.Transform(plaintext)
	if err != nil || len(canonicalPayload) == 0 || canonicalPayload[0] != '{' ||
		len(canonicalPayload) > MaxPayloadSize {
		return OpenedMessage{}, ErrInvalidPayload
	}
	return OpenedMessage{Header: envelope.Header, Payload: canonicalPayload}, nil
}

// InspectHeader parses only the untrusted routing header. Its sender ID may be
// used to select a locally paired key, but must never be treated as proof of
// identity until Open verifies the signature and decrypts the envelope.
func InspectHeader(encoded []byte) (Header, error) {
	if len(encoded) == 0 || len(encoded) > MaxEnvelopeSize {
		return Header{}, fmt.Errorf("%w: envelope size is outside the allowed range", ErrInvalidEnvelope)
	}
	canonicalInput, err := jcs.Transform(encoded)
	if err != nil {
		return Header{}, fmt.Errorf("%w: invalid JSON or duplicate property", ErrInvalidEnvelope)
	}
	decoder := json.NewDecoder(strings.NewReader(string(canonicalInput)))
	decoder.DisallowUnknownFields()
	var envelope Envelope
	if err := decoder.Decode(&envelope); err != nil {
		return Header{}, fmt.Errorf("%w: envelope fields are invalid", ErrInvalidEnvelope)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Header{}, fmt.Errorf("%w: envelope contains trailing JSON", ErrInvalidEnvelope)
	}
	if envelope.Protocol != Protocol || envelope.Version != Version ||
		envelope.Suite != Suite || !validMessageType(envelope.MessageType) {
		return Header{}, fmt.Errorf("%w: unsupported protocol, suite, or message type", ErrInvalidEnvelope)
	}
	return envelope.Header, nil
}

func MaxLifetime(messageType string) time.Duration {
	switch messageType {
	case "presence", "status", "pairing-request":
		return 24 * time.Hour
	case "pairing-approval", "session-request", "close":
		return 10 * time.Minute
	case "offer", "answer":
		return 5 * time.Minute
	default:
		return 0
	}
}

func validMessageType(messageType string) bool {
	return MaxLifetime(messageType) > 0
}

func hpkeInfo(sender, recipient string) []byte {
	return []byte(recipientInfoBase + sender + "\x00" + recipient)
}

func canonicalJSON(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return jcs.Transform(raw)
}
