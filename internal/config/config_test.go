package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validConfig = `{
  "device": {"label": "mido-test"},
  "mailbox": {
    "address": "device@example.invalid",
    "auth": "oauth2",
    "imap": {"host": "imap.example.invalid", "port": 993, "tls": true},
    "smtp": {"host": "smtp.example.invalid", "port": 465, "tls": true}
  },
  "runtime": {
    "state_dir": "/var/lib/mido-agent",
    "max_message_size": 1048576,
    "poll_min_seconds": 30,
    "poll_max_seconds": 300
  },
  "security": {
    "require_paired_peers": true,
    "allowed_services": ["ssh-admin", "http-health"]
  }
}`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadValidConfig(t *testing.T) {
	cfg, err := Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Device.Label != "mido-test" {
		t.Fatalf("device label = %q", cfg.Device.Label)
	}
}

func TestRejectsUnknownFields(t *testing.T) {
	body := strings.Replace(validConfig, `"label": "mido-test"`, `"label": "mido-test", "password": "must-not-be-configured"`, 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}

func TestRejectsInsecureMailEndpoint(t *testing.T) {
	body := strings.Replace(validConfig, `"tls": true`, `"tls": false`, 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected TLS=false to be rejected")
	}
}

func TestRejectsMultipleJSONValues(t *testing.T) {
	if _, err := Load(writeConfig(t, validConfig+"{}")); err == nil {
		t.Fatal("expected trailing JSON value to be rejected")
	}
}
