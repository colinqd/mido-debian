package trust

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/colinqd/mido-debian/internal/identity"
)

func TestPendingApprovalPersistenceAndRevocation(t *testing.T) {
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	bundle := peer.PublicBundle()
	fingerprint, err := store.ImportPending(bundle, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(fingerprint) != fingerprintChars {
		t.Fatalf("fingerprint length=%d", len(fingerprint))
	}
	if _, err := store.GetTrusted(bundle.DeviceID); err == nil {
		t.Fatal("pending peer trusted")
	}
	if err := store.Approve(bundle.DeviceID, "WRONGVALUE", 101); !errors.Is(err, ErrFingerprint) {
		t.Fatalf("wrong fingerprint error=%v", err)
	}
	if err := store.Approve(bundle.DeviceID, fingerprint, 101); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reloaded.GetTrusted(bundle.DeviceID); err != nil || got != bundle {
		t.Fatalf("trusted peer not restored: got=%+v err=%v", got, err)
	}
	if err := reloaded.Revoke(bundle.DeviceID, 102); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.GetTrusted(bundle.DeviceID); err == nil {
		t.Fatal("revoked peer trusted")
	}
}

func TestImportRejectsDuplicateOrChangedKeys(t *testing.T) {
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundle := peer.PublicBundle()
	if _, err := store.ImportPending(bundle, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportPending(bundle, 2); !errors.Is(err, ErrPeerAlreadyKnown) {
		t.Fatalf("duplicate error=%v", err)
	}
	changed := bundle
	changed.HPKEKeyID = "changed"
	if _, err := store.ImportPending(changed, 3); err == nil {
		t.Fatal("modified key bundle accepted")
	}
}

func TestTrustStoreRejectsSymlinkAndPermissiveFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("{\"version\":1,\"peers\":[]}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, fileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := os.Remove(filepath.Join(dir, fileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("{\"version\":1,\"peers\":[]}"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("permissive file accepted")
	}
}
