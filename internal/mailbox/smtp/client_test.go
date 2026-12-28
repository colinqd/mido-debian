package smtp

import (
	"context"
	"encoding/base64"
	"errors"
	"net/mail"
	"strings"
	"testing"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/mailbox"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	client, err := New(Config{
		Endpoint:       config.ServerEndpoint{Host: "smtp.example.invalid", Port: 587, TLSMode: "starttls"},
		Address:        "device@example.invalid",
		Username:       "device@example.invalid",
		AuthMode:       "oauth2",
		MaxMessageSize: 4096,
	}, SecretFunc(func(_ context.Context) (string, error) { return "test-token", nil }))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNewRejectsUnsafeTLSAndMissingCredentialSource(t *testing.T) {
	base := Config{
		Endpoint:       config.ServerEndpoint{Host: "smtp.example.invalid", Port: 587, TLSMode: "none"},
		Address:        "device@example.invalid",
		Username:       "device@example.invalid",
		AuthMode:       "oauth2",
		MaxMessageSize: 4096,
	}
	if _, err := New(base, SecretFunc(func(context.Context) (string, error) { return "token", nil })); err == nil {
		t.Fatal("expected unsupported TLS mode to be rejected")
	}
	base.Endpoint.TLSMode = "starttls"
	if _, err := New(base, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("expected missing secret source error, got %v", err)
	}
}

func TestBuildMessageEncodesERCPBody(t *testing.T) {
	client := testClient(t)
	body := []byte("{\"protocol\":\"mido-ercp\",\"version\":1,\"message_id\":\"m1\"}")
	wire, recipient, err := client.buildMessage(mailbox.OutboundMessage{
		To:          "peer@example.invalid",
		ContentType: ERCPContentType,
		Subject:     "设备会合请求",
		Body:        body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if recipient != "peer@example.invalid" {
		t.Fatalf("recipient = %q", recipient)
	}
	text := string(wire)
	for _, header := range []string{
		"From: <device@example.invalid>\r\n",
		"To: <peer@example.invalid>\r\n",
		"Content-Type: " + ERCPContentType + "; charset=utf-8\r\n",
		"Content-Transfer-Encoding: base64\r\n\r\n",
	} {
		if !strings.Contains(text, header) {
			t.Fatalf("message missing header %q", header)
		}
	}
	payload := strings.SplitN(text, "\r\n\r\n", 2)[1]
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(payload, "\r\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != string(body) {
		t.Fatalf("decoded body mismatch: %q", decoded)
	}
}

func TestBuildMessageRejectsHeaderInjection(t *testing.T) {
	client := testClient(t)
	_, _, err := client.buildMessage(mailbox.OutboundMessage{
		To:          "peer@example.invalid",
		ContentType: ERCPContentType,
		Subject:     "ok\r\nBcc: victim@example.invalid",
		Body:        []byte("{\"protocol\":\"mido-ercp\",\"version\":1}"),
	})
	if !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("expected ErrInvalidMessage, got %v", err)
	}
}

func TestBuildMessageRejectsNonERCPPayloads(t *testing.T) {
	client := testClient(t)
	tests := []struct {
		name string
		msg  mailbox.OutboundMessage
	}{
		{
			name: "wrong content type",
			msg:  mailbox.OutboundMessage{To: "peer@example.invalid", ContentType: "text/plain", Subject: "hello", Body: []byte("{\"protocol\":\"mido-ercp\",\"version\":1}")},
		},
		{
			name: "not an ERCP envelope",
			msg:  mailbox.OutboundMessage{To: "peer@example.invalid", ContentType: ERCPContentType, Subject: "hello", Body: []byte("{\"protocol\":\"mido-ercp\",\"version\":2,\"message\":\"hello\"}")},
		},
		{
			name: "display-name address",
			msg:  mailbox.OutboundMessage{To: "Peer <peer@example.invalid>", ContentType: ERCPContentType, Subject: "hello", Body: []byte("{\"protocol\":\"mido-ercp\",\"version\":1}")},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := client.buildMessage(test.msg); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("expected ErrInvalidMessage, got %v", err)
			}
		})
	}
}

func TestBuildMessageEnforcesConfiguredLimit(t *testing.T) {
	client := testClient(t)
	client.config.MaxMessageSize = 12
	_, _, err := client.buildMessage(mailbox.OutboundMessage{
		To: "peer@example.invalid", ContentType: ERCPContentType, Subject: "hello",
		Body: []byte("{\"protocol\":\"mido-ercp\",\"version\":1}"),
	})
	if !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("expected size error, got %v", err)
	}
}

func TestParsePlainAddress(t *testing.T) {
	for _, value := range []string{"User <user@example.invalid>", "user@example.invalid\r\nBcc:x@example.invalid"} {
		if _, err := parsePlainAddress(value); err == nil {
			t.Fatalf("expected address %q to be rejected", value)
		}
	}
	if got, err := parsePlainAddress("user@example.invalid"); err != nil || got != "user@example.invalid" {
		t.Fatalf("plain address rejected: %q, %v", got, err)
	}
	if _, err := mail.ParseAddress("user@example.invalid"); err != nil {
		t.Fatal(err)
	}
}

func TestValidSMTPHostRejectsHeaderInjection(t *testing.T) {
	for _, host := range []string{"smtp.example.invalid\r\nAUTH PLAIN", "bad host", "-bad.example", "bad_.example"} {
		if validSMTPHost(host) {
			t.Fatalf("expected SMTP host %q to be rejected", host)
		}
	}
	for _, host := range []string{"smtp.example.invalid", "localhost", "192.0.2.10", "2001:db8::1"} {
		if !validSMTPHost(host) {
			t.Fatalf("expected SMTP host %q to be accepted", host)
		}
	}
}
