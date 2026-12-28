package identity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateStablePublicBundleAndSignature(t *testing.T) {
	one, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	two, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if one.PublicBundle().DeviceID == two.PublicBundle().DeviceID {
		t.Fatal("independent identities received the same DeviceID")
	}
	bundle := one.PublicBundle()
	if len(bundle.SigningKeyID) != 43 || len(bundle.HPKEKeyID) != 43 {
		t.Fatal("key IDs must be unpadded base64url SHA-256 fingerprints")
	}
	if err := ValidatePublicBundle(bundle); err != nil {
		t.Fatal(err)
	}
	message := []byte("canonical signed message")
	signature := one.Sign(message)
	if !VerifySignature(bundle, message, signature) {
		t.Fatal("signature did not verify against the public bundle")
	}
	if VerifySignature(bundle, []byte("modified message"), signature) {
		t.Fatal("modified message unexpectedly verified")
	}
}

func TestLoadOrCreatePersistsIdentityWithoutPrivateKeyInBundle(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.PublicBundle() != second.PublicBundle() {
		t.Fatal("identity changed across LoadOrCreate")
	}
	encoded, err := json.Marshal(first.PublicBundle())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "signing_private_key") ||
		strings.Contains(string(encoded), "hpke_private_key") {
		t.Fatal("public bundle contains private-key fields")
	}
	info, err := os.Stat(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("identity file permissions = %04o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("identity directory permissions = %04o, want 0700", dirInfo.Mode().Perm())
	}
}

func TestSaveDoesNotOverwriteExistingIdentity(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Save(dir); err != ErrIdentityExists {
		t.Fatalf("Save error = %v, want ErrIdentityExists", err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PublicBundle() != first.PublicBundle() {
		t.Fatal("Save replaced the existing identity")
	}
}

func TestLoadRejectsSymlinkPermissiveAndCorruptFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	raw := []byte("{\"version\":1,\"signing_private_key\":\"x\",\"hpke_private_key\":\"y\"}")
	if err := os.WriteFile(target, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, identityFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected identity symlink to be rejected")
	}
	if err := os.Remove(filepath.Join(dir, identityFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, identityFile), raw, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected permissive identity file to be rejected")
	}
	if err := os.Chmod(filepath.Join(dir, identityFile), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected malformed key material to be rejected")
	}
}

func TestValidatePublicBundleRejectsTampering(t *testing.T) {
	id, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	bundle := id.PublicBundle()
	bundle.DeviceID = "mido1-tampered"
	if err := ValidatePublicBundle(bundle); err == nil {
		t.Fatal("expected modified DeviceID to be rejected")
	}
}
