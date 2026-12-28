package smtp

import (
	"bufio"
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
	"io"
	"math/big"
	"mime"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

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

func startLocalSMTPServer(t *testing.T) (int, *x509.CertPool, <-chan []byte, <-chan string) {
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

	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
	})

	received := make(chan []byte, 1)
	authDiagnostic := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		writer := bufio.NewWriter(conn)
		respond := func(response string) bool {
			if _, err := io.WriteString(writer, response); err != nil {
				return false
			}
			return writer.Flush() == nil
		}
		if !respond("220 localhost ESMTP ready\r\n") {
			return
		}

		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			switch strings.ToUpper(fields[0]) {
			case "EHLO":
				if !respond("250-localhost\r\n250-AUTH XOAUTH2\r\n250 SIZE 10485760\r\n") {
					return
				}
			case "AUTH":
				if len(fields) != 3 {
					authDiagnostic <- fmt.Sprintf("AUTH command field count was %d", len(fields))
					_ = respond("535 5.7.8 invalid authentication\r\n")
					return
				}
				if strings.ToUpper(fields[1]) != "XOAUTH2" {
					authDiagnostic <- "AUTH mechanism did not match XOAUTH2"
					_ = respond("535 5.7.8 invalid authentication\r\n")
					return
				}
				value, err := base64.StdEncoding.DecodeString(fields[2])
				if err != nil {
					authDiagnostic <- "AUTH initial response was not valid base64"
					_ = respond("535 5.7.8 invalid authentication\r\n")
					return
				}
				expected := []byte("user=device@example.invalid\x01auth=Bearer local-access-token\x01\x01")
				if !bytes.Equal(value, expected) {
					authDiagnostic <- fmt.Sprintf("AUTH initial response mismatch: got %d bytes, expected %d", len(value), len(expected))
					_ = respond("535 5.7.8 invalid authentication\r\n")
					return
				}
				if !respond("235 2.7.0 authentication successful\r\n") {
					return
				}
			case "MAIL", "RCPT":
				if !respond("250 2.1.0 accepted\r\n") {
					return
				}
			case "DATA":
				if !respond("354 end with <CRLF>.<CRLF>\r\n") {
					return
				}
				var data bytes.Buffer
				for {
					dataLine, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					if dataLine == ".\r\n" {
						break
					}
					if strings.HasPrefix(dataLine, "..") {
						dataLine = dataLine[1:]
					}
					data.WriteString(dataLine)
				}
				received <- data.Bytes()
				if !respond("250 2.0.0 message accepted\r\n") {
					return
				}
			case "QUIT":
				_ = respond("221 2.0.0 goodbye\r\n")
				return
			default:
				if !respond("500 5.5.1 command not recognized\r\n") {
					return
				}
			}
		}
	}()

	return listener.Addr().(*net.TCPAddr).Port, roots, received, authDiagnostic
}

func TestSMTPSendIntegrationImplicitTLSAndXOAUTH2(t *testing.T) {
	port, roots, received, authDiagnostic := startLocalSMTPServer(t)
	client, err := New(Config{
		Endpoint: config.ServerEndpoint{
			Host:    "localhost",
			Port:    port,
			TLSMode: "implicit",
		},
		Address:        "device@example.invalid",
		Username:       "device@example.invalid",
		AuthMode:       "oauth2",
		MaxMessageSize: 4096,
		RootCAs:        roots,
	}, SecretFunc(func(context.Context) (string, error) {
		return "local-access-token", nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	body := []byte("{\"protocol\":\"mido-ercp\",\"version\":1,\"message_id\":\"smtp-local-test\"}")
	err = client.Send(context.Background(), mailbox.OutboundMessage{
		To:          "peer@example.invalid",
		ContentType: ERCPContentType,
		Subject:     "local ERCP test",
		Body:        body,
	})
	if err != nil {
		select {
		case diagnostic := <-authDiagnostic:
			t.Fatalf("SMTP send failed: %v (local server diagnostic: %s)", err, diagnostic)
		default:
			t.Fatalf("SMTP send failed: %v", err)
		}
	}

	select {
	case raw := <-received:
		message, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		contentType, _, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != ERCPContentType {
			t.Fatalf("Content-Type = %q", contentType)
		}
		decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, message.Body))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(decoded, body) {
			t.Fatalf("SMTP body = %q, want %q", decoded, body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SMTP server did not receive DATA payload")
	}
}
