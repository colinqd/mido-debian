package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinqd/mido-debian/internal/identity"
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
