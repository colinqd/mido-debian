package imap

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	imapv2 "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/mailbox"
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



func startInMemoryIMAPServer(t *testing.T) (int, *x509.CertPool, *imapmemserver.User) {
	t.Helper()

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"localhost"},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to add test certificate to root pool")
	}

	backend := imapmemserver.New()
	user := imapmemserver.NewUser("device@example.invalid", "local-test-password")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	backend.AddUser(user)

	server := imapserver.New(&imapserver.Options{
		NewSession: func(_ *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return backend.NewSession(), nil, nil
		},
		Caps: imapv2.CapSet{
			imapv2.CapIMAP4rev1: {},
			imapv2.CapIMAP4rev2: {},
		},
	})
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = server.Close()
	})

	return listener.Addr().(*net.TCPAddr).Port, roots, user
}

func appendTestERCPMessage(t *testing.T, user *imapmemserver.User, messageID string) {
	t.Helper()

	body := fmt.Sprintf(
		"{\"protocol\":\"mido-ercp\",\"version\":1,\"message_id\":%q}",
		messageID,
	)
	raw := fmt.Sprintf(
		"From: peer@example.invalid\r\nTo: device@example.invalid\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: application/vnd.mido.ercp+json; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n",
		time.Now().UTC().Format(time.RFC1123Z),
		base64.StdEncoding.EncodeToString([]byte(body)),
	)
	_, err := user.Append("INBOX", bytes.NewReader([]byte(raw)), &imapv2.AppendOptions{})
	if err != nil {
		t.Fatal(err)
	}
}

func newIntegrationClient(t *testing.T, port int, roots *x509.CertPool) *Client {
	t.Helper()

	cfg := testConfig()
	cfg.Endpoint = config.ServerEndpoint{
		Host:    "localhost",
		Port:    port,
		TLSMode: "implicit",
	}
	cfg.RootCAs = roots
	cfg.AuthMode = "app_password"

	client, err := New(cfg, SecretFunc(func(context.Context) (string, error) {
		return "local-test-password", nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})
	return client
}

func TestIMAPIntegrationFetchCursorAndUIDValidityReset(t *testing.T) {
	port, roots, user := startInMemoryIMAPServer(t)
	appendTestERCPMessage(t, user, "first")

	client := newIntegrationClient(t, port, roots)
	messages, cursor, err := client.Fetch(context.Background(), mailbox.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 {
		t.Fatalf("first fetch returned %d messages, want 1", len(messages))
	}
	if messages[0].From != "peer@example.invalid" ||
		!strings.Contains(string(messages[0].Body), "\"message_id\":\"first\"") {
		t.Fatalf("unexpected first message: %+v", messages[0])
	}
	if cursor.UIDValidity == 0 || cursor.UID != 1 {
		t.Fatalf("unexpected cursor after first fetch: %+v", cursor)
	}

	repeated, sameCursor, err := client.Fetch(context.Background(), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(repeated) != 0 ||
		sameCursor.UIDValidity != cursor.UIDValidity ||
		sameCursor.UID != cursor.UID {
		t.Fatalf("cursor replay returned messages or changed cursor: messages=%d cursor=%+v", len(repeated), sameCursor)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	// Recreate the same mailbox. IMAP requires a new UIDVALIDITY value.
	if err := user.Delete("INBOX"); err != nil {
		t.Fatal(err)
	}
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	appendTestERCPMessage(t, user, "after-reset")

	resetClient := newIntegrationClient(t, port, roots)
	afterReset, resetCursor, err := resetClient.Fetch(context.Background(), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterReset) != 1 ||
		!strings.Contains(string(afterReset[0].Body), "\"message_id\":\"after-reset\"") {
		t.Fatalf("UIDVALIDITY reset fetch returned %d unexpected messages", len(afterReset))
	}
	if resetCursor.UIDValidity == cursor.UIDValidity || resetCursor.UID != 1 {
		t.Fatalf("UIDVALIDITY reset was not recognized: old=%+v new=%+v", cursor, resetCursor)
	}
}
