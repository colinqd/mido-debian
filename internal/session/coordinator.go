package session

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/colinqd/mido-debian/internal/ercp"
)

var (
	ErrSessionConflict = errors.New("session request conflicts with an existing session")
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionState    = errors.New("session is not in the required state")
)

type PresencePayload struct {
	Status       string   `json:"status"`
	Capabilities []string `json:"capabilities"`
	BootID       string   `json:"boot_id"`
}

type SessionRequestPayload struct {
	SessionID         string   `json:"session_id"`
	ClientNonce       string   `json:"client_nonce"`
	Transport         string   `json:"transport"`
	RequestedServices []string `json:"requested_services"`
	ExpiresAt         int64    `json:"expires_at"`
}

type SDPPayload struct {
	SessionID string `json:"session_id"`
	SDP       string `json:"sdp"`
}

type StatusPayload struct {
	SessionID string `json:"session_id"`
	Status    string `json:"status"`
}

type ClosePayload struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"`
}

type Event struct {
	Duplicate bool
	Session   *SessionRecord
	Presence  *PresenceRecord
	SDP       string
}

type Coordinator struct {
	store   *Store
	allowed map[string]struct{}
}

func NewCoordinator(store *Store, allowedServices []string) (*Coordinator, error) {
	if store == nil {
		return nil, errors.New("session coordinator requires a store")
	}
	allowed := make(map[string]struct{}, len(allowedServices))
	for _, id := range allowedServices {
		if !validIdentifier(id, 64) {
			return nil, fmt.Errorf("invalid allowed service ID %q", id)
		}
		if _, exists := allowed[id]; exists {
			return nil, fmt.Errorf("duplicate allowed service ID %q", id)
		}
		allowed[id] = struct{}{}
	}
	return &Coordinator{store: store, allowed: allowed}, nil
}

// Apply accepts only a message already authenticated and decrypted by ercphandler.
func (c *Coordinator) Apply(message ercp.OpenedMessage, now time.Time) (Event, error) {
	if c == nil || c.store == nil || now.IsZero() {
		return Event{}, errors.New("coordinator or clock is invalid")
	}
	h := message.Header
	if h.Protocol != ercp.Protocol || h.Version != ercp.Version || !validDeviceID(h.SenderDeviceID) ||
		!validMessageID(h.MessageID) || h.CreatedAt <= 0 || h.ExpiresAt <= now.Unix() || h.CreatedAt > now.Add(ercp.MaxClockSkew).Unix() {
		return Event{}, errors.New("authenticated ERCP header is outside the accepted session window")
	}
	switch h.MessageType {
	case "presence":
		var p PresencePayload
		if err := decodeCoordinationPayload(message.Payload, &p); err != nil {
			return Event{}, err
		}
		if p.Status != "online" && p.Status != "offline" {
			return Event{}, errors.New("presence status is invalid")
		}
		if len(p.Capabilities) > 32 || !validIdentifier(p.BootID, 64) {
			return Event{}, errors.New("presence fields are invalid")
		}
		for _, capability := range p.Capabilities {
			if !validIdentifier(capability, 64) {
				return Event{}, errors.New("presence capability is invalid")
			}
		}
		record := PresenceRecord{PeerDeviceID: h.SenderDeviceID, Status: p.Status, Capabilities: p.Capabilities, BootID: p.BootID, ObservedAt: now.Unix(), ExpiresAt: h.ExpiresAt}
		if err := c.store.SavePresence(record); err != nil {
			return Event{}, err
		}
		return Event{Presence: &record}, nil

	case "session-request":
		var p SessionRequestPayload
		if err := decodeCoordinationPayload(message.Payload, &p); err != nil {
			return Event{}, err
		}
		if !validIdentifier(p.SessionID, 64) || !validBase64URL(p.ClientNonce, 16) || p.Transport != "webrtc" ||
			p.ExpiresAt <= now.Unix() || p.ExpiresAt > now.Add(time.Hour).Unix() ||
			len(p.RequestedServices) == 0 || len(p.RequestedServices) > 16 {
			return Event{}, errors.New("session request fields are invalid")
		}
		seen := map[string]bool{}
		for _, id := range p.RequestedServices {
			if !validIdentifier(id, 64) || seen[id] {
				return Event{}, errors.New("session request contains invalid or duplicate service IDs")
			}
			if _, ok := c.allowed[id]; !ok {
				return Event{}, fmt.Errorf("requested service %q is not locally allowlisted", id)
			}
			seen[id] = true
		}
		if old, ok := c.store.GetSession(p.SessionID); ok {
			if old.PeerDeviceID != h.SenderDeviceID || old.ClientNonce != p.ClientNonce || old.Transport != p.Transport || !equalStrings(old.RequestedServices, p.RequestedServices) {
				return Event{}, ErrSessionConflict
			}
			return Event{Duplicate: true, Session: &old}, nil
		}
		r := SessionRecord{SessionID: p.SessionID, PeerDeviceID: h.SenderDeviceID, State: Requested, Transport: p.Transport,
			ClientNonce: p.ClientNonce, RequestedServices: append([]string(nil), p.RequestedServices...), RequestedAt: now.Unix(),
			ExpiresAt: p.ExpiresAt, UpdatedAt: now.Unix(), LastMessageID: h.MessageID}
		if err := c.store.SaveSession(r); err != nil {
			return Event{}, err
		}
		return Event{Session: &r}, nil

	case "offer", "answer":
		var p SDPPayload
		if err := decodeCoordinationPayload(message.Payload, &p); err != nil {
			return Event{}, err
		}
		if !validIdentifier(p.SessionID, 64) || len(p.SDP) == 0 || len(p.SDP) > 64<<10 || !strings.Contains(p.SDP, "v=0") {
			return Event{}, errors.New("SDP payload is invalid")
		}
		r, ok := c.store.GetSession(p.SessionID)
		if !ok {
			return Event{}, ErrSessionNotFound
		}
		if r.PeerDeviceID != h.SenderDeviceID {
			return Event{}, errors.New("SDP sender does not own this session")
		}
		if r.ExpiresAt <= now.Unix() {
			return Event{}, ErrSessionState
		}
		digest := sha256.Sum256([]byte(p.SDP))
		encodedDigest := base64.RawURLEncoding.EncodeToString(digest[:])
		if h.MessageType == "offer" {
			if r.State != Authorized {
				return Event{}, ErrSessionState
			}
			r.State = OfferSent
			r.OfferDigest = encodedDigest
		} else {
			if r.State != OfferSent {
				return Event{}, ErrSessionState
			}
			r.State = AnswerReceived
			r.AnswerDigest = encodedDigest
		}
		r.UpdatedAt, r.LastMessageID = now.Unix(), h.MessageID
		if err := c.store.SaveSession(r); err != nil {
			return Event{}, err
		}
		return Event{Session: &r, SDP: p.SDP}, nil

	case "status":
		var p StatusPayload
		if err := decodeCoordinationPayload(message.Payload, &p); err != nil {
			return Event{}, err
		}
		r, ok := c.store.GetSession(p.SessionID)
		if !ok {
			return Event{}, ErrSessionNotFound
		}
		if r.PeerDeviceID != h.SenderDeviceID || len(p.Status) == 0 || len(p.Status) > 32 {
			return Event{}, errors.New("remote status is invalid")
		}
		r.RemoteStatus = p.Status
		r.UpdatedAt, r.LastMessageID = now.Unix(), h.MessageID
		if err := c.store.SaveSession(r); err != nil {
			return Event{}, err
		}
		return Event{Session: &r}, nil

	case "close":
		var p ClosePayload
		if err := decodeCoordinationPayload(message.Payload, &p); err != nil {
			return Event{}, err
		}
		r, ok := c.store.GetSession(p.SessionID)
		if !ok {
			return Event{}, ErrSessionNotFound
		}
		if r.PeerDeviceID != h.SenderDeviceID {
			return Event{}, errors.New("close sender does not own this session")
		}
		if !CanTransition(r.State, Closing) {
			return Event{}, ErrSessionState
		}
		r.State = Closing
		r.CloseReason = safeReason(p.Reason)
		r.UpdatedAt, r.LastMessageID = now.Unix(), h.MessageID
		if err := c.store.SaveSession(r); err != nil {
			return Event{}, err
		}
		r.State = Closed
		r.UpdatedAt = now.Unix()
		if err := c.store.SaveSession(r); err != nil {
			return Event{}, err
		}
		return Event{Session: &r}, nil
	default:
		return Event{}, fmt.Errorf("unsupported coordination message type %q", h.MessageType)
	}
}

// Authorize is a local administrative decision; remote mail cannot call it.
func (c *Coordinator) Authorize(sessionID string, services []string, now time.Time) (SessionRecord, error) {
	r, ok := c.store.GetSession(sessionID)
	if !ok {
		return SessionRecord{}, ErrSessionNotFound
	}
	if r.State != Requested || now.IsZero() || r.ExpiresAt <= now.Unix() {
		return SessionRecord{}, ErrSessionState
	}
	if len(services) == 0 || len(services) > len(r.RequestedServices) {
		return SessionRecord{}, errors.New("authorized service list is invalid")
	}
	requested := map[string]bool{}
	for _, id := range r.RequestedServices {
		requested[id] = true
	}
	seen := map[string]bool{}
	for _, id := range services {
		if !requested[id] || seen[id] {
			return SessionRecord{}, errors.New("authorized services must be a unique subset of the request")
		}
		if _, ok := c.allowed[id]; !ok {
			return SessionRecord{}, errors.New("authorized service is not locally allowlisted")
		}
		seen[id] = true
	}
	r.State, r.AuthorizedServices, r.UpdatedAt = Authorized, append([]string(nil), services...), now.Unix()
	if err := c.store.SaveSession(r); err != nil {
		return SessionRecord{}, err
	}
	return r, nil
}

func (c *Coordinator) Reject(sessionID, reason string, now time.Time) (SessionRecord, error) {
	r, ok := c.store.GetSession(sessionID)
	if !ok {
		return SessionRecord{}, ErrSessionNotFound
	}
	if r.State != Requested || now.IsZero() || now.Unix() > r.ExpiresAt {
		return SessionRecord{}, ErrSessionState
	}
	r.State, r.CloseReason, r.UpdatedAt = Rejected, safeReason(reason), now.Unix()
	if err := c.store.SaveSession(r); err != nil {
		return SessionRecord{}, err
	}
	return r, nil
}

func (c *Coordinator) SetState(sessionID string, next State, now time.Time) (SessionRecord, error) {
	r, ok := c.store.GetSession(sessionID)
	if !ok {
		return SessionRecord{}, ErrSessionNotFound
	}
	if now.IsZero() || r.ExpiresAt <= now.Unix() || !CanTransition(r.State, next) {
		return SessionRecord{}, ErrSessionState
	}
	r.State, r.UpdatedAt = next, now.Unix()
	if err := c.store.SaveSession(r); err != nil {
		return SessionRecord{}, err
	}
	return r, nil
}

func decodeCoordinationPayload(data []byte, target any) error {
	if len(data) == 0 || len(data) > 128<<10 {
		return errors.New("coordination payload size is invalid")
	}
	canonical, err := jcs.Transform(data)
	if err != nil {
		return fmt.Errorf("coordination payload JSON is invalid: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(canonical)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("decode coordination payload: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("coordination payload contains trailing JSON")
	}
	return nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func safeReason(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 128 {
		value = value[:128]
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return "remote-close"
		}
	}
	if value == "" {
		return "unspecified"
	}
	return value
}
