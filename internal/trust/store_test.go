package trust

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/identity"
)

func TestPendingPeerCannotAuthenticateUntilFingerprintApproval(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	peerIdentity, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	bundle := peerIdentity.PublicBundle()
	addedAt := time.Unix(1_798_000_000, 0)

	if err := store.AddPending(bundle, addedAt); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Trusted(bundle.DeviceID); ok {
		t.Fatal("pending peer must not be returned as trusted")
	}
	if err := store.Approve(bundle.DeviceID, "wrong-signing-fingerprint", bundle.HPKEKeyID, addedAt.Add(time.Minute)); !errors.Is(err, ErrFingerprintCheck) {
		t.Fatalf("mismatched fingerprint error = %v", err)
	}
	if _, ok := store.Trusted(bundle.DeviceID); ok {
		t.Fatal("peer became trusted after mismatched fingerprint")
	}
	if err := store.Approve(bundle.DeviceID, bundle.SigningKeyID, bundle.HPKEKeyID, addedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	trusted, ok := store.Trusted(bundle.DeviceID)
	if !ok || trusted != bundle {
		t.Fatal("approved peer was not returned by Trusted")
	}
}

func TestTrustApprovalPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	bundle := peer.PublicBundle()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	addedAt := time.Unix(1_798_000_000, 0)
	if err := store.AddPending(bundle, addedAt); err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle.DeviceID, bundle.SigningKeyID, bundle.HPKEKeyID, addedAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.Trusted(bundle.DeviceID)
	if !ok || got != bundle {
		t.Fatal("trusted peer did not persist across restart")
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("trust-store file permissions = %04o, want 0600", info.Mode().Perm())
	}
}

func TestTrustStoreRejectsDuplicateAndRevokes(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	bundle := peer.PublicBundle()
	now := time.Unix(1_798_000_000, 0)
	if err := store.AddPending(bundle, now); err != nil {
		t.Fatal(err)
	}
	if err := store.AddPending(bundle, now); !errors.Is(err, ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v", err)
	}
	if err := store.Approve(bundle.DeviceID, bundle.SigningKeyID, bundle.HPKEKeyID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(bundle.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Trusted(bundle.DeviceID); ok {
		t.Fatal("revoked peer remained trusted")
	}
}

func TestTrustStoreRejectsSymlinkAndPermissiveFile(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.persistLocked(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fileName)
	target := filepath.Join(dir, "target")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("expected trust-store symlink to be rejected")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("expected permissive trust-store mode to be rejected")
	}
}
