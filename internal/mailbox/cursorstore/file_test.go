package cursorstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/colinqd/mido-debian/internal/mailbox"
)

func TestLoadSaveCursorAndPrivateModes(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cursor != (mailbox.Cursor{}) {
		t.Fatalf("empty state returned nonzero cursor: %+v", cursor)
	}

	want := mailbox.Cursor{UIDValidity: 7123, UID: 456}
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("loaded cursor = %+v, want %+v", got, want)
	}

	info, err := os.Stat(filepath.Join(dir, stateFileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("cursor permissions = %04o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("state directory permissions = %04o, want 0700", dirInfo.Mode().Perm())
	}
}

func TestLoadRejectsPermissiveFilesAndUnknownFields(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, stateFileName)
	if err := os.WriteFile(path, []byte("{\"version\":1,\"uid_validity\":1,\"uid\":2,\"unexpected\":true}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected unknown JSON field to be rejected")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected permissive file mode to be rejected")
	}
}

func TestLoadRejectsSymlinkAndUnsupportedVersion(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("{\"version\":1,\"uid_validity\":1,\"uid\":2}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, stateFileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected cursor symlink to be rejected")
	}
	if err := os.Remove(filepath.Join(dir, stateFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stateFileName), []byte("{\"version\":99,\"uid_validity\":1,\"uid\":2}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected unsupported cursor version to be rejected")
	}
}
