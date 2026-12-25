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
    "imap": {"host": "imap.example.invalid", "port": 993, "tls_mode": "implicit"},
    "smtp": {"host": "smtp.example.invalid", "port": 465, "tls_mode": "implicit"}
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
	body := strings.Replace(validConfig, `"tls_mode": "implicit"`, `"tls_mode": "none"`, 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected unsupported TLS mode to be rejected")
	}
}

func TestRejectsMultipleJSONValues(t *testing.T) {
	if _, err := Load(writeConfig(t, validConfig+"{}")); err == nil {
		t.Fatal("expected trailing JSON value to be rejected")
	}
}

func TestRejectsDisplayNameInMailboxAddress(t *testing.T) {
	body := strings.Replace(validConfig, "device@example.invalid", "Device <device@example.invalid>", 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected mailbox address with display name to be rejected")
	}
}

func TestRejectsUnpairedPeerMode(t *testing.T) {
	body := strings.Replace(validConfig, `"require_paired_peers": true`, `"require_paired_peers": false`, 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected unpaired peer mode to be rejected")
	}
}

func TestRejectsMalformedHostname(t *testing.T) {
	body := strings.Replace(validConfig, "imap.example.invalid", "bad host.example.invalid", 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected malformed hostname to be rejected")
	}
}

func TestAllowsSingleLabelLocalHostname(t *testing.T) {
	if !validHostname("mailpit") {
		t.Fatal("expected single-label hostname to be valid for local test services")
	}
}

func TestAllowsSTARTTLSMode(t *testing.T) {
	body := strings.Replace(validConfig, `"tls_mode": "implicit"`, `"tls_mode": "starttls"`, 1)
	if _, err := Load(writeConfig(t, body)); err != nil {
		t.Fatalf("expected STARTTLS mode to be accepted: %v", err)
	}
}
