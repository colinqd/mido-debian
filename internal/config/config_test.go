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

func TestAcceptsExplicitLoopbackServiceTarget(t *testing.T) {
	body := strings.Replace(validConfig,
		`"allowed_services": ["ssh-admin", "http-health"]`,
		`"allowed_services": ["ssh-admin", "http-health"], "service_targets": [{"id":"ssh-admin","host":"127.0.0.1","port":22}]`, 1)
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load() rejected a valid loopback target: %v", err)
	}
	if len(cfg.Security.ServiceTargets) != 1 || cfg.Security.ServiceTargets[0].ID != "ssh-admin" {
		t.Fatalf("service targets = %+v", cfg.Security.ServiceTargets)
	}
}

func TestRejectsUnsafeServiceTargetMappings(t *testing.T) {
	tests := []struct {
		name   string
		target string
	}{
		{name: "LAN address", target: `{"id":"ssh-admin","host":"192.168.1.20","port":22}`},
		{name: "public address", target: `{"id":"ssh-admin","host":"8.8.8.8","port":53}`},
		{name: "hostname", target: `{"id":"ssh-admin","host":"localhost","port":22}`},
		{name: "wildcard", target: `{"id":"ssh-admin","host":"0.0.0.0","port":22}`},
		{name: "unlisted ID", target: `{"id":"admin-shell","host":"127.0.0.1","port":22}`},
		{name: "invalid port", target: `{"id":"ssh-admin","host":"127.0.0.1","port":70000}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := strings.Replace(validConfig,
				`"allowed_services": ["ssh-admin", "http-health"]`,
				`"allowed_services": ["ssh-admin", "http-health"], "service_targets": [`+test.target+`]`, 1)
			if _, err := Load(writeConfig(t, body)); err == nil {
				t.Fatal("Load() accepted an unsafe service target")
			}
		})
	}
}

func TestRejectsRelativeStateDirectory(t *testing.T) {
	body := strings.Replace(validConfig, `"/var/lib/mido-agent"`, `"var/lib/mido-agent"`, 1)
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("expected relative state directory to be rejected")
	}
}


func TestValidatesPeerMailboxAddressMapping(t *testing.T) {
	deviceID := "mido1-" + strings.Repeat("a", 52)
	body := strings.Replace(validConfig,
		`"auth": "oauth2",`,
		`"auth": "oauth2", "peer_mailboxes": [{"device_id":"`+deviceID+`","address":"peer@example.invalid"}],`, 1)
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("valid peer mailbox mapping rejected: %v", err)
	}
	if len(cfg.Mailbox.PeerMailboxes) != 1 || cfg.Mailbox.PeerMailboxes[0].DeviceID != deviceID {
		t.Fatalf("peer mailbox mappings = %+v", cfg.Mailbox.PeerMailboxes)
	}
}

func TestRejectsInvalidPeerMailboxMappings(t *testing.T) {
	deviceID := "mido1-" + strings.Repeat("a", 52)
	tests := []struct {
		name string
		list string
	}{
		{name: "invalid device ID", list: `[{"device_id":"not-a-device","address":"peer@example.invalid"}]`},
		{name: "display name address", list: `[{"device_id":"` + deviceID + `","address":"Peer <peer@example.invalid>"}]`},
		{name: "header injection", list: `[{"device_id":"` + deviceID + `","address":"peer@example.invalid\r\nBcc: victim@example.invalid"}]`},
		{name: "duplicate device ID", list: `[{"device_id":"` + deviceID + `","address":"one@example.invalid"},{"device_id":"` + deviceID + `","address":"two@example.invalid"}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := strings.Replace(validConfig, `"auth": "oauth2",`, `"auth": "oauth2", "peer_mailboxes": `+test.list+`,`, 1)
			if _, err := Load(writeConfig(t, body)); err == nil {
				t.Fatal("invalid peer mailbox mapping was accepted")
			}
		})
	}
}
