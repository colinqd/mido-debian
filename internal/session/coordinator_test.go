package session

import (
	"context"
	"encoding/base64"
	"errors"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/ercp"
	"github.com/colinqd/mido-debian/internal/identity"
)

func testDeviceID(t *testing.T) string {
	t.Helper()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id.PublicBundle().DeviceID
}

func testMessage(messageType, peer, messageID string, payload any, now time.Time) ercp.OpenedMessage {
	data, _ := json.Marshal(payload)
	return ercp.OpenedMessage{Header: ercp.Header{Protocol: ercp.Protocol, Version: ercp.Version, MessageType: messageType,
		SenderDeviceID: peer, MessageID: messageID, CreatedAt: now.Unix(), ExpiresAt: now.Add(5 * time.Minute).Unix()}, Payload: data}
}

func TestStorePersistsPrivateSessionMetadata(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	peer := testDeviceID(t)
	now := time.Now().UTC().Truncate(time.Second)
	r := SessionRecord{SessionID: "s-1", PeerDeviceID: peer, State: Requested, Transport: "webrtc",
		ClientNonce:       base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		RequestedServices: []string{"ssh"}, RequestedAt: now.Unix(), ExpiresAt: now.Add(5 * time.Minute).Unix(),
		UpdatedAt: now.Unix(), LastMessageID: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
	if err := store.SaveSession(r); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, storeFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("session file mode = %o", info.Mode().Perm())
	}
	store2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := store2.GetSession(r.SessionID)
	if !ok || got.PeerDeviceID != peer {
		t.Fatalf("session did not survive reload: %#v", got)
	}
}

func TestCoordinatorRequiresLocalAuthorizationAndKeepsStatusAdvisory(t *testing.T) {
	peer := testDeviceID(t)
	store, err := NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCoordinator(store, []string{"ssh", "web"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	msgID := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	req := SessionRequestPayload{SessionID: "session-1", ClientNonce: base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		Transport: "webrtc", RequestedServices: []string{"ssh"}, ExpiresAt: now.Add(4 * time.Minute).Unix()}
	if _, err := c.Apply(testMessage("session-request", peer, msgID, req, now), now); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(testMessage("offer", peer, msgID, SDPPayload{SessionID: req.SessionID, SDP: "v=0\r\n"}, now), now); err == nil {
		t.Fatal("offer accepted before local authorization")
	}
	r, err := c.Authorize(req.SessionID, []string{"ssh"}, now)
	if err != nil || r.State != Authorized {
		t.Fatalf("authorize: state=%s err=%v", r.State, err)
	}
	offerID := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if _, err := c.Apply(testMessage("offer", peer, offerID, SDPPayload{SessionID: req.SessionID, SDP: "v=0\r\n"}, now), now); err != nil {
		t.Fatal(err)
	}
	answerID := base64.RawURLEncoding.EncodeToString([]byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if _, err := c.Apply(testMessage("answer", peer, answerID, SDPPayload{SessionID: req.SessionID, SDP: "v=0\r\n"}, now), now); err != nil {
		t.Fatal(err)
	}
	before, _ := store.GetSession(req.SessionID)
	statusID := base64.RawURLEncoding.EncodeToString([]byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if _, err := c.Apply(testMessage("status", peer, statusID, StatusPayload{SessionID: req.SessionID, Status: "connected"}, now), now); err != nil {
		t.Fatal(err)
	}
	after, _ := store.GetSession(req.SessionID)
	if after.State != before.State || after.RemoteStatus != "connected" {
		t.Fatalf("remote status changed local state: before=%s after=%s", before.State, after.State)
	}
	if after.OfferDigest == "" || after.AnswerDigest == "" {
		t.Fatal("SDP digests were not persisted")
	}
	data, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "v=0") || strings.Contains(string(data), "a=ice-pwd") {
		t.Fatal("raw SDP was persisted")
	}
}

func TestStoreRejectsIllegalStateTransition(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	record := SessionRecord{
		SessionID:         "transition-check",
		PeerDeviceID:      testDeviceID(t),
		State:             Requested,
		Transport:         "webrtc",
		ClientNonce:       base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		RequestedServices: []string{"ssh"},
		RequestedAt:       now.Unix(),
		ExpiresAt:         now.Add(5 * time.Minute).Unix(),
		UpdatedAt:         now.Unix(),
		LastMessageID:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	}
	if err := store.SaveSession(record); err != nil {
		t.Fatal(err)
	}
	record.State = Active
	record.UpdatedAt = now.Add(time.Second).Unix()
	if err := store.SaveSession(record); err == nil {
		t.Fatal("store accepted a state jump that bypasses authorization and negotiation")
	}
}


func TestCoordinatorProcessorAdaptsAuthenticatedMessages(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewCoordinator(store, []string{"ssh"})
	if err != nil {
		t.Fatal(err)
	}
	processor, err := NewCoordinatorProcessor(coordinator)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	processor.Clock = func() time.Time { return now }
	peer := testDeviceID(t)
	messageID := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	message := testMessage("presence", peer, messageID, PresencePayload{
		Status: "online",
		Capabilities: []string{"webrtc-datachannel"},
		BootID: base64.RawURLEncoding.EncodeToString([]byte("boot-id-12345678")),
	}, now)
	if err := processor.Process(context.Background(), message); err != nil {
		t.Fatal(err)
	}
	presence, ok := store.GetPresence(peer)
	if !ok || presence.Status != "online" {
		t.Fatalf("presence was not persisted: %+v", presence)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	otherPeer := testDeviceID(t)
	otherMessage := testMessage("presence", otherPeer, messageID, PresencePayload{
		Status: "online",
		Capabilities: []string{"webrtc-datachannel"},
		BootID: base64.RawURLEncoding.EncodeToString([]byte("boot-id-12345678")),
	}, now)
	if err := processor.Process(ctx, otherMessage); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled processor error = %v", err)
	}
	if _, ok := store.GetPresence(otherPeer); ok {
		t.Fatal("cancelled processor persisted a presence")
	}
}
