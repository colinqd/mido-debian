// Package smtp implements the ERCP SMTP submission adapter.
package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	netsmtp "net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/mailbox"
	mailauth "github.com/colinqd/mido-debian/internal/mailbox/auth"
)

const ERCPContentType = "application/vnd.mido.ercp+json"

var (
	ErrInvalidMessage        = errors.New("invalid ERCP SMTP message")
	ErrSTARTTLSUnavailable   = errors.New("SMTP server does not advertise STARTTLS")
	ErrCredentialUnavailable = errors.New("mailbox credential source is unavailable")
)

// SecretSource supplies a short-lived OAuth access token or provider-issued
// app password. Implementations should read from a protected local source and
// must never log or persist returned values in plaintext logs.
type SecretSource interface {
	Secret(context.Context) (string, error)
}

type SecretFunc func(context.Context) (string, error)

func (f SecretFunc) Secret(ctx context.Context) (string, error) {
	return f(ctx)
}

type Config struct {
	Endpoint       config.ServerEndpoint
	Address        string
	Username       string
	AuthMode       string
	MaxMessageSize int64
	DialTimeout    time.Duration
	RootCAs        *x509.CertPool
}

type Client struct {
	config       Config
	secretSource SecretSource
}

func New(cfg Config, secrets SecretSource) (*Client, error) {
	if !validSMTPHost(cfg.Endpoint.Host) || cfg.Endpoint.Port < 1 || cfg.Endpoint.Port > 65535 {
		return nil, errors.New("SMTP endpoint host and port are invalid")
	}
	if cfg.Endpoint.TLSMode != "implicit" && cfg.Endpoint.TLSMode != "starttls" {
		return nil, errors.New("SMTP TLS mode must be implicit or starttls")
	}
	if cfg.AuthMode != "oauth2" && cfg.AuthMode != "app_password" {
		return nil, errors.New("SMTP auth mode must be oauth2 or app_password")
	}
	if strings.TrimSpace(cfg.Username) == "" || strings.ContainsAny(cfg.Username, "\r\n\x00\x01") {
		return nil, errors.New("SMTP username is required and must not contain control characters")
	}
	if _, err := parsePlainAddress(cfg.Address); err != nil {
		return nil, fmt.Errorf("SMTP sender address: %w", err)
	}
	if cfg.MaxMessageSize < 1024 || cfg.MaxMessageSize > 10<<20 {
		return nil, errors.New("SMTP maximum message size must be between 1024 and 10485760 bytes")
	}
	if secrets == nil {
		return nil, ErrCredentialUnavailable
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 10 * time.Second
	}
	return &Client{config: cfg, secretSource: secrets}, nil
}

func (c *Client) Send(ctx context.Context, message mailbox.OutboundMessage) error {
	wireMessage, recipient, err := c.buildMessage(message)
	if err != nil {
		return err
	}
	secret, err := c.secretSource.Secret(ctx)
	if err != nil || strings.TrimSpace(secret) == "" {
		return errors.New("mailbox credential retrieval failed")
	}

	conn, err := c.dial(ctx)
	if err != nil {
		return fmt.Errorf("connect to SMTP endpoint: %w", err)
	}
	defer conn.Close()

	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stopCancel()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := netsmtp.NewClient(conn, c.config.Endpoint.Host)
	if err != nil {
		return fmt.Errorf("initialize SMTP session: %w", err)
	}
	defer client.Close()

	tlsVerified := c.config.Endpoint.TLSMode == "implicit"
	if c.config.Endpoint.TLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return ErrSTARTTLSUnavailable
		}
		if err := client.StartTLS(c.tlsConfig()); err != nil {
			return fmt.Errorf("establish SMTP STARTTLS: %w", err)
		}
		tlsVerified = true
	}

	var smtpAuth netsmtp.Auth
	switch c.config.AuthMode {
	case "oauth2":
		xoauth2, err := mailauth.NewXOAUTH2(c.config.Username, secret)
		if err != nil {
			return errors.New("mailbox OAuth credential is invalid")
		}
		smtpAuth = xoauth2.SMTP()
	case "app_password":
		smtpAuth = netsmtp.PlainAuth("", c.config.Username, secret, c.config.Endpoint.Host)
	}
	if !tlsVerified {
		return errors.New("SMTP authentication requires a verified TLS connection")
	}
	if err := client.Auth(verifiedTLSAuth{delegate: smtpAuth}); err != nil {
		// Do not propagate a provider's AUTH diagnostic: a hostile endpoint
		// could echo credential material in its response text. Preserve only
		// the safe capability failure emitted by our XOAUTH2 adapter.
		if errors.Is(err, mailauth.ErrXOAUTH2Unavailable) {
			return errors.New("SMTP server did not advertise XOAUTH2 on the verified TLS session")
		}
		return errors.New("SMTP authentication failed")
	}

	from, _ := parsePlainAddress(c.config.Address)
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("SMTP MAIL FROM failed: %w", err)
	}
	if err := client.Rcpt(recipient); err != nil {
		return fmt.Errorf("SMTP RCPT TO failed: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA command failed: %w", err)
	}
	if _, err := writer.Write(wireMessage); err != nil {
		_ = writer.Close()
		return fmt.Errorf("write SMTP message: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish SMTP DATA: %w", err)
	}
	// The server has acknowledged the complete DATA payload. A failed QUIT
	// must not turn an accepted message into a retryable delivery error.
	_ = client.Quit()
	return nil
}

// verifiedTLSAuth supplies the TLS fact to net/smtp.Auth after this package
// has completed certificate-verified implicit TLS or STARTTLS. net/smtp does
// not infer this state from a net.Conn that was wrapped before NewClient.
type verifiedTLSAuth struct {
	delegate netsmtp.Auth
}

func (a verifiedTLSAuth) Start(server *netsmtp.ServerInfo) (string, []byte, error) {
	if server == nil {
		return "", nil, errors.New("SMTP server information is unavailable")
	}
	verified := *server
	verified.TLS = true
	return a.delegate.Start(&verified)
}

func (a verifiedTLSAuth) Next(challenge []byte, more bool) ([]byte, error) {
	return a.delegate.Next(challenge, more)
}

func (c *Client) buildMessage(message mailbox.OutboundMessage) ([]byte, string, error) {
	from, err := parsePlainAddress(c.config.Address)
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid sender address", ErrInvalidMessage)
	}
	to, err := parsePlainAddress(message.To)
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid recipient address", ErrInvalidMessage)
	}
	if message.ContentType != ERCPContentType {
		return nil, "", fmt.Errorf("%w: content type is not the ERCP JSON media type", ErrInvalidMessage)
	}
	if message.Subject == "" || strings.ContainsAny(message.Subject, "\r\n") || len(message.Subject) > 512 {
		return nil, "", fmt.Errorf("%w: subject is empty or contains invalid characters", ErrInvalidMessage)
	}
	if int64(len(message.Body)) > c.config.MaxMessageSize {
		return nil, "", fmt.Errorf("%w: message exceeds configured size limit", ErrInvalidMessage)
	}
	var envelope struct {
		Protocol string `json:"protocol"`
		Version  int    `json:"version"`
	}
	if err := json.Unmarshal(message.Body, &envelope); err != nil || envelope.Protocol != "mido-ercp" || envelope.Version != 1 {
		return nil, "", fmt.Errorf("%w: body is not a valid mido-ercp version 1 envelope", ErrInvalidMessage)
	}

	var out bytes.Buffer
	fmt.Fprintf(&out, "From: %s\r\n", (&mail.Address{Address: from}).String())
	fmt.Fprintf(&out, "To: %s\r\n", (&mail.Address{Address: to}).String())
	fmt.Fprintf(&out, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", message.Subject))
	fmt.Fprintf(&out, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	out.WriteString("MIME-Version: 1.0\r\n")
	fmt.Fprintf(&out, "Content-Type: %s; charset=utf-8\r\n", ERCPContentType)
	fmt.Fprintf(&out, "Content-Transfer-Encoding: base64\r\n\r\n")

	encoded := base64.StdEncoding.EncodeToString(message.Body)
	for len(encoded) > 0 {
		lineLength := 76
		if len(encoded) < lineLength {
			lineLength = len(encoded)
		}
		out.WriteString(encoded[:lineLength])
		out.WriteString("\r\n")
		encoded = encoded[lineLength:]
	}
	return out.Bytes(), to, nil
}

func validSMTPHost(host string) bool {
	if host == "" || strings.TrimSpace(host) != host || len(host) > 253 || strings.ContainsAny(host, "\r\n\t /\\") {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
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

func parsePlainAddress(value string) (string, error) {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return "", errors.New("address contains invalid whitespace or line breaks")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value || parsed.Name != "" {
		return "", errors.New("address must be one plain mailbox address")
	}
	return parsed.Address, nil
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	address := net.JoinHostPort(c.config.Endpoint.Host, strconv.Itoa(c.config.Endpoint.Port))
	dialer := net.Dialer{Timeout: c.config.DialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if c.config.Endpoint.TLSMode != "implicit" {
		return conn, nil
	}
	tlsConn := tls.Client(conn, c.tlsConfig())
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SMTP implicit TLS handshake failed: %w", err)
	}
	return tlsConn, nil
}

func (c *Client) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: c.config.Endpoint.Host,
		RootCAs:    c.config.RootCAs,
	}
}

// Verify interfaces at compile time; no network connection is opened until Send.
var _ mailbox.Sender = (*Client)(nil)
