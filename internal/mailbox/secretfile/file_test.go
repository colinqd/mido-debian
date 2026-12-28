package secretfile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReadsProtectedCredentialFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mailbox-secret")
	if err := os.WriteFile(path, []byte("fake-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := source.Secret(context.Background())
	if err != nil || secret != "fake-token" {
		t.Fatalf("Secret() = %q, %v", secret, err)
	}
}

func TestRejectsPermissiveAndSymlinkFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("fake-token"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Secret(context.Background()); err == nil {
		t.Fatal("accepted group/world-readable credential file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "secret-link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	linkSource, err := New(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := linkSource.Secret(context.Background()); err == nil {
		t.Fatal("accepted credential symlink")
	}
}

func TestHonorsCancellationAndRejectsMalformedSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("bad\nsecret"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := source.Secret(ctx); err == nil {
		t.Fatal("ignored cancelled context")
	}
	if _, err := source.Secret(context.Background()); err == nil {
		t.Fatal("accepted multiline credential")
	}
}
