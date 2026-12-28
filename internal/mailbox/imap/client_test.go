package imap

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/colinqd/mido-debian/internal/config"
)

func testConfig() Config {
	return Config{
		Endpoint:       config.ServerEndpoint{Host: "imap.example.invalid", Port: 993, TLSMode: "implicit"},
		Mailbox:        "INBOX",
		Username:       "device@example.invalid",
		AuthMode:       "oauth2",
		MaxMessageSize: 4096,
	}
}

func TestNewValidatesTLSAndCredentials(t *testing.T) {
	secrets := SecretFunc(func(context.Context) (string, error) { return "test-token", nil })
	cfg := testConfig()
	cfg.Endpoint.TLSMode = "none"
	if _, err := New(cfg, secrets); err == nil {
		t.Fatal("expected unsupported TLS mode to be rejected")
	}
	cfg = testConfig()
	if _, err := New(cfg, nil); err == nil {
		t.Fatal("expected missing credential source to be rejected")
	}
	cfg = testConfig()
	cfg.Endpoint.Host = "imap.example.invalid\r\nAUTH PLAIN"
	if _, err := New(cfg, secrets); err == nil {
		t.Fatal("expected host header injection to be rejected")
	}
}

func TestNewAppliesBoundedDefaults(t *testing.T) {
	cfg := testConfig()
	cfg.Mailbox = ""
	cfg.BatchSize = 0
	cfg.PollInterval = 0
	client, err := New(cfg, SecretFunc(func(context.Context) (string, error) { return "test-token", nil }))
	if err != nil {
		t.Fatal(err)
	}
	if client.cfg.Mailbox != DefaultMailbox || client.cfg.BatchSize != DefaultBatchSize || client.cfg.PollInterval != 30*time.Second {
		t.Fatalf("unexpected defaults: mailbox=%q batch=%d poll=%s", client.cfg.Mailbox, client.cfg.BatchSize, client.cfg.PollInterval)
	}
}

func TestDecodeERCPMessageBase64(t *testing.T) {
	body := []byte("{\"protocol\":\"mido-ercp\",\"version\":1,\"message_id\":\"msg-1\"}")
	raw := fmt.Sprintf("From: peer@example.invalid\r\nDate: Mon, 28 Dec 2026 10:00:00 +0000\r\nContent-Type: application/vnd.mido.ercp+json; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n", base64.StdEncoding.EncodeToString(body))
	decoded, from, date, err := decodeERCPMessage([]byte(raw), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != string(body) {
		t.Fatalf("decoded body = %q", decoded)
	}
	if from != "peer@example.invalid" {
		t.Fatalf("from = %q", from)
	}
	if date.IsZero() {
		t.Fatal("expected parsed RFC 5322 date")
	}
}

func TestDecodeERCPMessageRejectsInvalidContent(t *testing.T) {
	validBody := "{\"protocol\":\"mido-ercp\",\"version\":1}"
	tests := []struct {
		name string
		raw  string
		max  int64
	}{
		{
			name: "wrong MIME type",
			raw:  "Content-Type: text/plain\r\n\r\n" + validBody,
			max:  4096,
		},
		{
			name: "wrong ERCP version",
			raw:  "Content-Type: application/vnd.mido.ercp+json\r\n\r\n{\"protocol\":\"mido-ercp\",\"version\":2}",
			max:  4096,
		},
		{
			name: "oversized raw mail",
			raw:  "Content-Type: application/vnd.mido.ercp+json\r\n\r\n" + validBody + strings.Repeat("x", 100),
			max:  100,
		},
		{
			name: "unsupported transfer encoding",
			raw:  "Content-Type: application/vnd.mido.ercp+json\r\nContent-Transfer-Encoding: x-unknown\r\n\r\n" + validBody,
			max:  4096,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := decodeERCPMessage([]byte(test.raw), test.max); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("expected ErrInvalidMessage, got %v", err)
			}
		})
	}
}

func TestValidHost(t *testing.T) {
	for _, host := range []string{"imap.example.invalid\r\nLOGIN", "bad host", "-bad.example", "bad_.example"} {
		if validHost(host) {
			t.Fatalf("expected invalid host %q to be rejected", host)
		}
	}
	for _, host := range []string{"imap.example.invalid", "localhost", "192.0.2.10", "2001:db8::1"} {
		if !validHost(host) {
			t.Fatalf("expected host %q to be accepted", host)
		}
	}
}

func TestBeginOperationPreventsOverlap(t *testing.T) {
	client, err := New(testConfig(), SecretFunc(func(context.Context) (string, error) { return "test-token", nil }))
	if err != nil {
		t.Fatal(err)
	}
	_, finish, err := client.beginOperation(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.beginOperation(context.Background()); err == nil {
		t.Fatal("expected concurrent operation to be rejected")
	}
	finish()
	if _, finish, err := client.beginOperation(context.Background()); err != nil {
		t.Fatal(err)
	} else {
		finish()
	}
}
