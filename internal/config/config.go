package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Device   DeviceConfig   `json:"device"`
	Mailbox  MailboxConfig  `json:"mailbox"`
	Runtime  RuntimeConfig  `json:"runtime"`
	Security SecurityConfig `json:"security"`
}

type DeviceConfig struct {
	Label string `json:"label"`
}

type MailboxConfig struct {
	Address       string         `json:"address"`
	Auth          string         `json:"auth"`
	IMAP          ServerEndpoint `json:"imap"`
	SMTP          ServerEndpoint `json:"smtp"`
	PeerMailboxes []PeerMailbox  `json:"peer_mailboxes"`
}

type ServerEndpoint struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	TLSMode string `json:"tls_mode"`
}

type PeerMailbox struct {
	DeviceID string `json:"device_id"`
	Address  string `json:"address"`
}

type RuntimeConfig struct {
	StateDir       string `json:"state_dir"`
	MaxMessageSize int64  `json:"max_message_size"`
	PollMinSeconds int    `json:"poll_min_seconds"`
	PollMaxSeconds int    `json:"poll_max_seconds"`
}

type ServiceTarget struct {
	ID   string `json:"id"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type SecurityConfig struct {
	RequirePairedPeers bool            `json:"require_paired_peers"`
	AllowedServices    []string        `json:"allowed_services"`
	ServiceTargets     []ServiceTarget `json:"service_targets"`
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()

	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("config contains multiple JSON values")
		}
		return Config{}, fmt.Errorf("read config trailer: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.Device.Label) == "" {
		return errors.New("device.label is required")
	}
	address, err := mail.ParseAddress(c.Mailbox.Address)
	if err != nil || address.Address != strings.TrimSpace(c.Mailbox.Address) {
		return errors.New("mailbox.address must contain one plain email address")
	}
	if c.Mailbox.Auth != "oauth2" && c.Mailbox.Auth != "app_password" {
		return errors.New("mailbox.auth must be oauth2 or app_password")
	}
	if err := validateEndpoint("mailbox.imap", c.Mailbox.IMAP); err != nil {
		return err
	}
	if err := validateEndpoint("mailbox.smtp", c.Mailbox.SMTP); err != nil {
		return err
	}
	if len(c.Mailbox.PeerMailboxes) > 256 {
		return errors.New("mailbox.peer_mailboxes exceeds 256 peers")
	}
	peerIDs := make(map[string]struct{}, len(c.Mailbox.PeerMailboxes))
	for _, peer := range c.Mailbox.PeerMailboxes {
		if !validPeerDeviceID(peer.DeviceID) {
			return errors.New("mailbox.peer_mailboxes contains an invalid DeviceID")
		}
		if _, exists := peerIDs[peer.DeviceID]; exists {
			return fmt.Errorf("mailbox.peer_mailboxes contains duplicate DeviceID %q", peer.DeviceID)
		}
		peerAddress, err := mail.ParseAddress(peer.Address)
		if err != nil || peerAddress.Address != peer.Address || strings.TrimSpace(peer.Address) != peer.Address {
			return errors.New("mailbox.peer_mailboxes address must be one plain email address")
		}
		peerIDs[peer.DeviceID] = struct{}{}
	}
	if strings.TrimSpace(c.Runtime.StateDir) == "" || !filepath.IsAbs(c.Runtime.StateDir) {
		return errors.New("runtime.state_dir must be an absolute path")
	}
	if c.Runtime.MaxMessageSize < 1024 || c.Runtime.MaxMessageSize > 10<<20 {
		return errors.New("runtime.max_message_size must be between 1024 and 10485760 bytes")
	}
	if c.Runtime.PollMinSeconds < 15 || c.Runtime.PollMaxSeconds < c.Runtime.PollMinSeconds || c.Runtime.PollMaxSeconds > 3600 {
		return errors.New("runtime polling interval is invalid")
	}
	if !c.Security.RequirePairedPeers {
		return errors.New("security.require_paired_peers must be true")
	}
	seen := make(map[string]struct{}, len(c.Security.AllowedServices))
	for _, service := range c.Security.AllowedServices {
		service = strings.TrimSpace(service)
		if !validServiceID(service) {
			return fmt.Errorf("security.allowed_services contains invalid service ID %q", service)
		}
		if _, ok := seen[service]; ok {
			return fmt.Errorf("security.allowed_services contains duplicate %q", service)
		}
		seen[service] = struct{}{}
	}
	targetIDs := make(map[string]struct{}, len(c.Security.ServiceTargets))
	for _, target := range c.Security.ServiceTargets {
		if !validServiceID(target.ID) {
			return fmt.Errorf("security.service_targets contains invalid service ID %q", target.ID)
		}
		if _, ok := seen[target.ID]; !ok {
			return fmt.Errorf("service target %q is not present in allowed_services", target.ID)
		}
		if _, exists := targetIDs[target.ID]; exists {
			return fmt.Errorf("security.service_targets contains duplicate %q", target.ID)
		}
		ip := net.ParseIP(strings.TrimSpace(target.Host))
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("service target %q must use a literal loopback IP address", target.ID)
		}
		if target.Port < 1 || target.Port > 65535 {
			return fmt.Errorf("service target %q port must be between 1 and 65535", target.ID)
		}
		targetIDs[target.ID] = struct{}{}
	}
	return nil
}

func validateEndpoint(name string, endpoint ServerEndpoint) error {
	host := strings.TrimSpace(endpoint.Host)
	if host == "" {
		return fmt.Errorf("%s.host is required", name)
	}
	if net.ParseIP(host) == nil && !validHostname(host) {
		return fmt.Errorf("%s.host must be a valid hostname or IP address", name)
	}
	if endpoint.Port < 1 || endpoint.Port > 65535 {
		return fmt.Errorf("%s.port must be between 1 and 65535", name)
	}
	if endpoint.TLSMode != "implicit" && endpoint.TLSMode != "starttls" {
		return fmt.Errorf("%s.tls_mode must be implicit or starttls", name)
	}
	return nil
}

func validHostname(host string) bool {
	if len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func validServiceID(value string) bool {
	if len(value) == 0 || len(value) > 48 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, r := range value[1:] {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}

func validPeerDeviceID(value string) bool {
	if len(value) != 58 || !strings.HasPrefix(value, "mido1-") {
		return false
	}
	for _, r := range value[6:] {
		if !((r >= 'a' && r <= 'z') || (r >= '2' && r <= '7')) {
			return false
		}
	}
	return true
}
