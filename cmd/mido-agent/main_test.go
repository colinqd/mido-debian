package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/identity"
	mailoutbox "github.com/colinqd/mido-debian/internal/mailbox/outbox"
	sessioncoord "github.com/colinqd/mido-debian/internal/session"
	"github.com/colinqd/mido-debian/internal/trust"
)

func TestIdentityInitAndShowPrintOnlyPublicBundle(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"identity", "init", "--state-dir", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("identity init code=%d stderr=%s", code, stderr.String())
	}
	var first identity.PublicBundle
	if err := json.Unmarshal(stdout.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if err := identity.ValidatePublicBundle(first); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	if code := run([]string{"identity", "show", "--state-dir", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("identity show code=%d stderr=%s", code, stderr.String())
	}
	var second identity.PublicBundle
	if err := json.Unmarshal(stdout.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("identity changed between init and show")
	}
	privateFile := filepath.Join(dir, "device-identity.json")
	data, err := os.ReadFile(privateFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stdout.Bytes(), []byte("signing_private_key")) ||
		bytes.Contains(stdout.Bytes(), []byte("hpke_private_key")) {
		t.Fatal("CLI output exposed private key fields")
	}
	if !bytes.Contains(data, []byte("signing_private_key")) {
		t.Fatal("private identity file is missing private key fields")
	}
}

func TestPeerImportApproveListAndRevoke(t *testing.T) {
	stateDir := t.TempDir()
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(t.TempDir(), "peer.json")
	bundleJSON, err := json.Marshal(peer.PublicBundle())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundlePath, bundleJSON, 0644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"peer", "import", "--state-dir", stateDir, "--bundle", bundlePath}, &stdout, &stderr); code != 0 {
		t.Fatalf("peer import code=%d stderr=%s", code, stderr.String())
	}
	var imported struct {
		DeviceID    string `json:"device_id"`
		Fingerprint string `json:"fingerprint"`
		Status      string `json:"status"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &imported); err != nil {
		t.Fatal(err)
	}
	if imported.DeviceID != peer.PublicBundle().DeviceID || imported.Status != string(trust.StatusPending) {
		t.Fatalf("unexpected import result: %+v", imported)
	}

	stdout.Reset()
	if code := run([]string{
		"peer", "approve", "--state-dir", stateDir,
		"--device-id", imported.DeviceID, "--fingerprint", "WRONG",
	}, &stdout, &stderr); code == 0 {
		t.Fatal("wrong fingerprint unexpectedly approved")
	}
	stdout.Reset()
	if code := run([]string{
		"peer", "approve", "--state-dir", stateDir,
		"--device-id", imported.DeviceID, "--fingerprint", imported.Fingerprint,
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("peer approve code=%d stderr=%s", code, stderr.String())
	}

	stdout.Reset()
	if code := run([]string{"peer", "list", "--state-dir", stateDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("peer list code=%d stderr=%s", code, stderr.String())
	}
	var listed []peerSummary
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Status != trust.StatusTrusted {
		t.Fatalf("unexpected peer list: %+v", listed)
	}

	stdout.Reset()
	if code := run([]string{"peer", "revoke", "--state-dir", stateDir, "--device-id", imported.DeviceID}, &stdout, &stderr); code != 0 {
		t.Fatalf("peer revoke code=%d stderr=%s", code, stderr.String())
	}
	peerStore, err := trust.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peerStore.GetTrusted(imported.DeviceID); err == nil {
		t.Fatal("revoked peer remains trusted")
	}
}

func TestPeerImportRejectsSymlinkAndMissingBundle(t *testing.T) {
	stateDir := t.TempDir()
	valid, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "bundle.json")
	data, err := json.Marshal(valid.PublicBundle())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"peer", "import", "--state-dir", stateDir, "--bundle", link}, &stdout, &stderr); code == 0 {
		t.Fatal("symlink public bundle unexpectedly accepted")
	}
	if _, err := readPublicBundle(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing public bundle unexpectedly accepted")
	}
}

func TestReadPublicBundleRejectsDuplicateAndUnknownJSONFields(t *testing.T) {
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(peer.PublicBundle())
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	duplicatePath := filepath.Join(dir, "duplicate.json")
	duplicate := strings.Replace(string(encoded), `"version":1`, `"version":1,"version":1`, 1)
	if err := os.WriteFile(duplicatePath, []byte(duplicate), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPublicBundle(duplicatePath); err == nil {
		t.Fatal("duplicate JSON property unexpectedly accepted")
	}

	unknownPath := filepath.Join(dir, "unknown.json")
	var value map[string]any
	if err := json.Unmarshal(encoded, &value); err != nil {
		t.Fatal(err)
	}
	value["unexpected"] = true
	unknown, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unknownPath, unknown, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPublicBundle(unknownPath); err == nil {
		t.Fatal("unknown public bundle field unexpectedly accepted")
	}
}

func TestTwoDevicePairingCeremony(t *testing.T) {
	stateA := t.TempDir()
	stateB := t.TempDir()

	var stdout, stderr bytes.Buffer
	createIdentity := func(stateDir string) identity.PublicBundle {
		t.Helper()
		stdout.Reset()
		if code := run([]string{"identity", "init", "--state-dir", stateDir}, &stdout, &stderr); code != 0 {
			t.Fatalf("identity init failed: %s", stderr.String())
		}
		var bundle identity.PublicBundle
		if err := json.Unmarshal(stdout.Bytes(), &bundle); err != nil {
			t.Fatal(err)
		}
		if err := identity.ValidatePublicBundle(bundle); err != nil {
			t.Fatal(err)
		}
		return bundle
	}

	bundleA := createIdentity(stateA)
	bundleB := createIdentity(stateB)

	writeBundle := func(bundle identity.PublicBundle) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "public-bundle.json")
		data, err := json.Marshal(bundle)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pathA := writeBundle(bundleA)
	pathB := writeBundle(bundleB)

	importPeer := func(localState, remoteBundlePath string) importResult {
		t.Helper()
		stdout.Reset()
		if code := run([]string{"peer", "import", "--state-dir", localState, "--bundle", remoteBundlePath}, &stdout, &stderr); code != 0 {
			t.Fatalf("peer import failed: %s", stderr.String())
		}
		var result importResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != string(trust.StatusPending) {
			t.Fatalf("import status=%q, want pending", result.Status)
		}
		return result
	}

	// Each side imports the other as pending. Neither can authenticate the
	// other until the separately exchanged short fingerprints are approved.
	pendingBOnA := importPeer(stateA, pathB)
	pendingAOnB := importPeer(stateB, pathA)
	storeA, err := trust.New(stateA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := trust.New(stateB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.GetTrusted(bundleB.DeviceID); err == nil {
		t.Fatal("device A trusted B before fingerprint approval")
	}
	if _, err := storeB.GetTrusted(bundleA.DeviceID); err == nil {
		t.Fatal("device B trusted A before fingerprint approval")
	}

	// In an actual deployment these values are compared over an independent
	// authenticated channel (e.g. an in-person or pre-authenticated channel).
	approve := func(localState, deviceID, fingerprint string) {
		t.Helper()
		stdout.Reset()
		if code := run([]string{
			"peer", "approve", "--state-dir", localState,
			"--device-id", deviceID, "--fingerprint", fingerprint,
		}, &stdout, &stderr); code != 0 {
			t.Fatalf("peer approval failed: %s", stderr.String())
		}
	}
	approve(stateA, bundleB.DeviceID, pendingBOnA.Fingerprint)
	approve(stateB, bundleA.DeviceID, pendingAOnB.Fingerprint)

	// Each CLI invocation opens its own store instance. Reload both stores to
	// observe the durable state written by the approval commands.
	storeA, err = trust.New(stateA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err = trust.New(stateB)
	if err != nil {
		t.Fatal(err)
	}

	gotB, err := storeA.GetTrusted(bundleB.DeviceID)
	if err != nil || gotB != bundleB {
		t.Fatalf("device A did not trust B after approval: err=%v", err)
	}
	gotA, err := storeB.GetTrusted(bundleA.DeviceID)
	if err != nil || gotA != bundleA {
		t.Fatalf("device B did not trust A after approval: err=%v", err)
	}
}

func TestSessionCLIRequiresLocalServiceApproval(t *testing.T) {
	stateDir := t.TempDir()
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	store, err := sessioncoord.NewStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	record := sessioncoord.SessionRecord{
		SessionID:         "cli-session",
		PeerDeviceID:      peer.PublicBundle().DeviceID,
		State:             sessioncoord.Requested,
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

	configPath := filepath.Join(t.TempDir(), "config.json")
	configData := []byte(`{
  "device": {"label":"test"},
  "mailbox": {
    "address":"test@example.com",
    "auth":"app_password",
    "imap":{"host":"imap.example.com","port":993,"tls_mode":"implicit"},
    "smtp":{"host":"smtp.example.com","port":465,"tls_mode":"implicit"}
  },
  "runtime":{"state_dir":"` + stateDir + `","max_message_size":2048,"poll_min_seconds":15,"poll_max_seconds":30},
  "security":{"require_paired_peers":true,"allowed_services":["ssh","web"],"service_targets":[{"id":"ssh","host":"127.0.0.1","port":22},{"id":"web","host":"127.0.0.1","port":8080}]}
}`)
	if err := os.WriteFile(configPath, configData, 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"session", "approve", "--state-dir", stateDir, "--config", configPath, "--session-id", record.SessionID, "--services", "web"}, &stdout, &stderr); code == 0 {
		t.Fatal("CLI approved a service that was not requested")
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"session", "approve", "--state-dir", stateDir, "--config", configPath, "--session-id", record.SessionID, "--services", "ssh"}, &stdout, &stderr); code != 0 {
		t.Fatalf("session approve code=%d stderr=%s", code, stderr.String())
	}
	reloaded, err := sessioncoord.NewStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.GetSession(record.SessionID)
	if !ok || got.State != sessioncoord.Authorized || len(got.AuthorizedServices) != 1 || got.AuthorizedServices[0] != "ssh" {
		t.Fatalf("unexpected authorized session: %+v", got)
	}

	stdout.Reset()
	if code := run([]string{"session", "list", "--state-dir", stateDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("session list code=%d stderr=%s", code, stderr.String())
	}
	var listed []sessioncoord.SessionRecord
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].State != sessioncoord.Authorized {
		t.Fatalf("unexpected session list: %+v", listed)
	}
}

func TestMailCommandValidatesSubcommandAndConfigBeforeConnecting(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"mail", "unknown"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown mail subcommand code = %d, want 2", code)
	}
	stdout.Reset()
	stderr.Reset()
	missingConfig := filepath.Join(t.TempDir(), "missing.json")
	if code := run([]string{"mail", "receive", "--config", missingConfig}, &stdout, &stderr); code != 1 {
		t.Fatalf("missing mail config code = %d, want 1", code)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"mail", "send-worker", "--config", missingConfig}, &stdout, &stderr); code != 1 {
		t.Fatalf("missing SMTP worker config code = %d, want 1", code)
	}
}

func TestMailAnnounceRequiresConfiguredPeerMailbox(t *testing.T) {
	var stdout, stderr bytes.Buffer
	configPath := writeTestConfig(t)
	if code := run([]string{"mail", "announce", "--config", configPath, "--peer-device-id", "mido1-" + strings.Repeat("a", 52)}, &stdout, &stderr); code != 1 {
		t.Fatalf("announce without peer mapping code = %d, want 1; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "peer mailbox address is not configured") {
		t.Fatalf("unexpected announce error: %s", stderr.String())
	}
}

func writeTestConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{
		"device": {"label":"test"},
		"mailbox": {
			"address":"device@example.invalid",
			"auth":"oauth2",
			"imap":{"host":"imap.example.invalid","port":993,"tls_mode":"implicit"},
			"smtp":{"host":"smtp.example.invalid","port":465,"tls_mode":"implicit"}
		},
		"runtime":{"state_dir":"/tmp/mido-agent-test","max_message_size":1048576,"poll_min_seconds":30,"poll_max_seconds":300},
		"security":{"require_paired_peers":true,"allowed_services":[]}
	}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}


func TestQueueSessionStatusRequiresTrustedConfiguredPeer(t *testing.T) {
	stateDir := t.TempDir()
	local, err := identity.LoadOrCreate(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	peers, err := trust.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := peers.ImportPending(peer.PublicBundle(), time.Now().UTC().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := peers.Approve(peer.PublicBundle().DeviceID, fingerprint, time.Now().UTC().Unix()); err != nil {
		t.Fatal(err)
	}
	_ = local

	now := time.Now().UTC().Truncate(time.Second)
	cfg := config.Config{}
	status, err := queueSessionStatus(cfg, stateDir, peer.PublicBundle().DeviceID, "session-1", "authorized", now)
	if err != nil || status != "not-configured" {
		t.Fatalf("missing mapping result=%q err=%v", status, err)
	}

	cfg.Mailbox.PeerMailboxes = []config.PeerMailbox{{DeviceID: peer.PublicBundle().DeviceID, Address: "peer@example.com"}}
	status, err = queueSessionStatus(cfg, stateDir, peer.PublicBundle().DeviceID, "session-1", "authorized", now)
	if err != nil || !strings.HasPrefix(status, "queued:") {
		t.Fatalf("configured mapping result=%q err=%v", status, err)
	}
	queue, err := mailoutbox.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	items := queue.List()
	if len(items) != 1 || items[0].Message.To != "peer@example.com" || items[0].Message.Subject != "MIDO-ERCP-v1-status" {
		t.Fatalf("unexpected status outbox items: %+v", items)
	}
}
