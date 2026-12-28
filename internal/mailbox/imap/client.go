// Package imap implements the ERCP mailbox receiver over IMAP.
package imap

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	imapv2 "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/colinqd/mido-debian/internal/config"
	"github.com/colinqd/mido-debian/internal/mailbox"
	mailauth "github.com/colinqd/mido-debian/internal/mailbox/auth"
)

const (
	DefaultMailbox    = "INBOX"
	DefaultBatchSize  = 100
	InitialScanWindow = 500
)

var (
	ErrUIDMetadataUnavailable = errors.New("IMAP server did not provide UIDVALIDITY or UIDNEXT")
	ErrInvalidMessage         = errors.New("message is not a valid ERCP v1 message")
)

// SecretSource supplies a short-lived OAuth access token or provider-specific
// app password. The adapter never stores or logs the returned value.
type SecretSource interface {
	Secret(context.Context) (string, error)
}

type SecretFunc func(context.Context) (string, error)

func (f SecretFunc) Secret(ctx context.Context) (string, error) { return f(ctx) }

type Config struct {
	Endpoint       config.ServerEndpoint
	Mailbox        string
	Username       string
	AuthMode       string
	MaxMessageSize int64
	BatchSize      int
	PollInterval   time.Duration
	DialTimeout    time.Duration
	RootCAs        *x509.CertPool
}

type Client struct {
	mu              sync.Mutex
	operationMu     sync.Mutex
	operationCancel context.CancelFunc
	operationDone   chan struct{}
	cfg             Config
	secrets         SecretSource
	conn            net.Conn
	imap            *imapclient.Client
	notify          chan struct{}
	idleDisabled    bool
	closed          bool
}

func New(cfg Config, secrets SecretSource) (*Client, error) {
	if !validHost(cfg.Endpoint.Host) || cfg.Endpoint.Port < 1 || cfg.Endpoint.Port > 65535 {
		return nil, errors.New("IMAP endpoint host and port are invalid")
	}
	if cfg.Endpoint.TLSMode != "implicit" && cfg.Endpoint.TLSMode != "starttls" {
		return nil, errors.New("IMAP TLS mode must be implicit or starttls")
	}
	if cfg.AuthMode != "oauth2" && cfg.AuthMode != "app_password" {
		return nil, errors.New("IMAP auth mode must be oauth2 or app_password")
	}
	if strings.TrimSpace(cfg.Username) == "" || strings.ContainsAny(cfg.Username, "\r\n\x00\x01") {
		return nil, errors.New("IMAP username is required and must not contain control characters")
	}
	if cfg.Mailbox == "" {
		cfg.Mailbox = DefaultMailbox
	}
	if strings.ContainsAny(cfg.Mailbox, "\r\n\x00") {
		return nil, errors.New("IMAP mailbox name contains invalid control characters")
	}
	if cfg.MaxMessageSize < 1024 || cfg.MaxMessageSize > 10<<20 {
		return nil, errors.New("IMAP maximum message size must be between 1024 and 10485760 bytes")
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = DefaultBatchSize
	}
	if cfg.BatchSize > 500 {
		return nil, errors.New("IMAP batch size must not exceed 500 messages")
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 30 * time.Second
	}
	if cfg.PollInterval < 15*time.Second || cfg.PollInterval > time.Hour {
		return nil, errors.New("IMAP poll interval must be between 15 seconds and one hour")
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 10 * time.Second
	}
	if secrets == nil {
		return nil, errors.New("IMAP credential source is unavailable")
	}
	return &Client{cfg: cfg, secrets: secrets, notify: make(chan struct{}, 1)}, nil
}

// Wait blocks until the mailbox changes or the fallback polling interval
// elapses. IDLE is treated as an optimization, never as the source of truth.
func (c *Client) Wait(ctx context.Context) error {
	waitCtx, finish, err := c.beginOperation(ctx)
	if err != nil {
		return err
	}
	defer finish()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnected(waitCtx); err != nil {
		return err
	}
	if c.idleDisabled {
		return waitTimer(waitCtx, c.cfg.PollInterval)
	}

	idle, err := c.imap.Idle()
	if err != nil {
		// Some IMAP services do not implement IDLE consistently. Disable it
		// for this connection and use bounded UID polling instead.
		c.idleDisabled = true
		return waitTimer(waitCtx, c.cfg.PollInterval)
	}

	timer := time.NewTimer(c.cfg.PollInterval)
	defer timer.Stop()
	var waitErr error
	select {
	case <-waitCtx.Done():
		waitErr = waitCtx.Err()
	case <-c.notify:
	case <-timer.C:
	case <-c.imap.Closed():
		waitErr = errors.New("IMAP connection closed while idling")
	}

	closeErr := idle.Close()
	idleErr := idle.Wait()
	if waitErr != nil {
		return waitErr
	}
	if closeErr != nil {
		return fmt.Errorf("stop IMAP IDLE: %w", closeErr)
	}
	if idleErr != nil {
		return fmt.Errorf("finish IMAP IDLE: %w", idleErr)
	}
	return nil
}

// Fetch reads a bounded UID range after cursor. If UIDVALIDITY changed, it
// starts from a recent bounded window rather than rescanning the whole folder.
func (c *Client) Fetch(ctx context.Context, cursor mailbox.Cursor) ([]mailbox.InboundMessage, mailbox.Cursor, error) {
	operationCtx, finish, err := c.beginOperation(ctx)
	if err != nil {
		return nil, cursor, err
	}
	defer finish()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnected(operationCtx); err != nil {
		return nil, cursor, err
	}
	stopContext, err := c.bindContext(operationCtx)
	if err != nil {
		return nil, cursor, err
	}
	defer stopContext()

	selected, err := c.imap.Select(c.cfg.Mailbox, &imapv2.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, cursor, fmt.Errorf("select IMAP mailbox: %w", err)
	}
	if selected.UIDValidity == 0 || selected.UIDNext == 0 {
		return nil, cursor, ErrUIDMetadataUnavailable
	}
	upper := uint32(selected.UIDNext - 1)
	validity := selected.UIDValidity
	next := mailbox.Cursor{UIDValidity: validity, UID: cursor.UID}

	if upper == 0 {
		return nil, mailbox.Cursor{UIDValidity: validity}, nil
	}
	if cursor.UIDValidity != validity {
		start := uint32(1)
		if upper > InitialScanWindow {
			start = upper - InitialScanWindow + 1
		}
		next.UID = start - 1
	} else if cursor.UID >= upper {
		next.UID = upper
		return nil, next, nil
	} else {
		next.UID = cursor.UID
	}

	start := next.UID + 1
	if start == 0 || start > upper {
		return nil, next, nil
	}
	end := start + uint32(c.cfg.BatchSize) - 1
	if end < start || end > upper {
		end = upper
	}

	uidSet := imapv2.UIDSet{}
	uidSet.AddRange(imapv2.UID(start), imapv2.UID(end))
	searchData, err := c.imap.UIDSearch(&imapv2.SearchCriteria{UID: []imapv2.UIDSet{uidSet}}, nil).Wait()
	if err != nil {
		return nil, next, fmt.Errorf("search IMAP UIDs: %w", err)
	}
	uids := searchData.AllUIDs()
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })

	messages := make([]mailbox.InboundMessage, 0, len(uids))
	if len(uids) > 0 {
		fetchSet := imapv2.UIDSetNum(uids...)
		partialSize := c.cfg.MaxMessageSize + 1
		fetch := c.imap.Fetch(fetchSet, &imapv2.FetchOptions{
			UID:          true,
			InternalDate: true,
			RFC822Size:   true,
			BodySection: []*imapv2.FetchItemBodySection{{
				Peek:    true,
				Partial: &imapv2.SectionPartial{Offset: 0, Size: partialSize},
			}},
		})
		for {
			item := fetch.Next()
			if item == nil {
				break
			}
			var uid uint32
			var internalDate time.Time
			var raw []byte
			var tooLarge bool
			for {
				data := item.Next()
				if data == nil {
					break
				}
				switch value := data.(type) {
				case imapclient.FetchItemDataUID:
					uid = uint32(value.UID)
				case imapclient.FetchItemDataInternalDate:
					internalDate = value.Time
				case imapclient.FetchItemDataRFC822Size:
					tooLarge = value.Size > c.cfg.MaxMessageSize
				case imapclient.FetchItemDataBodySection:
					if value.Literal == nil || tooLarge {
						continue
					}
					var readErr error
					raw, readErr = io.ReadAll(io.LimitReader(value.Literal, c.cfg.MaxMessageSize+1))
					if readErr != nil {
						_ = fetch.Close()
						return messages, next, fmt.Errorf("read IMAP message body: %w", readErr)
					}
					if int64(len(raw)) > c.cfg.MaxMessageSize {
						tooLarge = true
						raw = nil
					}
				}
			}
			if uid > next.UID {
				next.UID = uid
			}
			if uid == 0 || tooLarge || len(raw) == 0 {
				continue
			}
			decoded, from, date, decodeErr := decodeERCPMessage(raw, c.cfg.MaxMessageSize)
			if decodeErr != nil {
				// Mail outside ERCP v1 is ignored, but its UID is still advanced
				// to avoid repeatedly fetching malformed or unrelated messages.
				continue
			}
			if !internalDate.IsZero() {
				date = internalDate
			}
			messages = append(messages, mailbox.InboundMessage{
				ProviderID: fmt.Sprintf("imap:%d:%d", validity, uid),
				From:       from,
				ReceivedAt: date,
				Body:       decoded,
			})
		}
		if err := fetch.Close(); err != nil {
			return messages, next, fmt.Errorf("finish IMAP FETCH: %w", err)
		}
	}
	if end > next.UID {
		next.UID = end
	}
	return messages, next, nil
}

func (c *Client) ensureConnected(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed {
		return errors.New("IMAP client is closed")
	}
	if c.imap != nil {
		select {
		case <-c.imap.Closed():
			_ = c.imap.Close()
			c.imap = nil
			c.conn = nil
		default:
			return nil
		}
	}

	address := net.JoinHostPort(c.cfg.Endpoint.Host, strconv.Itoa(c.cfg.Endpoint.Port))
	dialer := net.Dialer{Timeout: c.cfg.DialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("dial IMAP endpoint: %w", err)
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()

	deadline := time.Now().Add(30 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.cfg.Endpoint.Host, RootCAs: c.cfg.RootCAs}
	opts := &imapclient.Options{
		TLSConfig: tlsConfig,
		UnilateralDataHandler: &imapclient.UnilateralDataHandler{
			Mailbox: func(data *imapclient.UnilateralDataMailbox) {
				if data.NumMessages != nil {
					select {
					case c.notify <- struct{}{}:
					default:
					}
				}
			},
		},
	}

	var client *imapclient.Client
	if c.cfg.Endpoint.TLSMode == "implicit" {
		tlsConn := tls.Client(conn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return fmt.Errorf("IMAP implicit TLS handshake failed: %w", err)
		}
		conn = tlsConn
		client = imapclient.New(conn, opts)
		if err := client.WaitGreeting(); err != nil {
			_ = client.Close()
			return fmt.Errorf("IMAP greeting failed: %w", err)
		}
	} else {
		client, err = imapclient.NewStartTLS(conn, opts)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("IMAP STARTTLS negotiation failed: %w", err)
		}
	}

	secret, err := c.secrets.Secret(ctx)
	if err != nil || strings.TrimSpace(secret) == "" {
		_ = client.Close()
		return errors.New("IMAP credential retrieval failed")
	}
	switch c.cfg.AuthMode {
	case "oauth2":
		xoauth2, err := mailauth.NewXOAUTH2(c.cfg.Username, secret)
		if err != nil {
			_ = client.Close()
			return errors.New("IMAP OAuth credential is invalid")
		}
		if err := client.Authenticate(xoauth2); err != nil {
			_ = client.Close()
			return errors.New("IMAP XOAUTH2 authentication failed")
		}
	case "app_password":
		if err := client.Login(c.cfg.Username, secret).Wait(); err != nil {
			_ = client.Close()
			return errors.New("IMAP password authentication failed")
		}
	}
	if _, err := client.Select(c.cfg.Mailbox, &imapv2.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		_ = client.Close()
		return fmt.Errorf("select IMAP mailbox: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	c.conn = conn
	c.imap = client
	c.idleDisabled = false
	return nil
}

func (c *Client) bindContext(ctx context.Context) (func(), error) {
	if c.conn == nil {
		return nil, errors.New("IMAP connection is unavailable")
	}
	conn := c.conn
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	return func() {
		stop()
		_ = conn.SetDeadline(time.Time{})
	}, nil
}

func (c *Client) beginOperation(parent context.Context) (context.Context, func(), error) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	c.operationMu.Lock()
	if c.operationCancel != nil {
		c.operationMu.Unlock()
		cancel()
		return nil, nil, errors.New("another IMAP operation is already active")
	}
	c.operationCancel = cancel
	c.operationDone = done
	c.operationMu.Unlock()

	finish := func() {
		cancel()
		c.operationMu.Lock()
		if c.operationDone == done {
			c.operationCancel = nil
			c.operationDone = nil
			close(done)
		}
		c.operationMu.Unlock()
	}
	return ctx, finish, nil
}

func (c *Client) Close() error {
	c.operationMu.Lock()
	cancel := c.operationCancel
	done := c.operationDone
	if cancel != nil {
		cancel()
	}
	c.operationMu.Unlock()
	if done != nil {
		<-done
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.imap == nil {
		return nil
	}
	client := c.imap
	c.imap = nil
	c.conn = nil
	if err := client.Logout().Wait(); err != nil {
		_ = client.Close()
		return err
	}
	return client.Close()
}

func waitTimer(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func validHost(host string) bool {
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

func decodeERCPMessage(raw []byte, maxSize int64) ([]byte, string, time.Time, error) {
	if int64(len(raw)) > maxSize {
		return nil, "", time.Time{}, ErrInvalidMessage
	}
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, "", time.Time{}, fmt.Errorf("%w: malformed RFC 5322 message", ErrInvalidMessage)
	}
	contentType, _, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(contentType, "application/vnd.mido.ercp+json") {
		return nil, "", time.Time{}, ErrInvalidMessage
	}

	var bodyReader io.Reader = message.Body
	switch strings.ToLower(strings.TrimSpace(message.Header.Get("Content-Transfer-Encoding"))) {
	case "", "7bit", "8bit", "binary":
	case "base64":
		bodyReader = base64.NewDecoder(base64.StdEncoding, message.Body)
	case "quoted-printable":
		bodyReader = quotedprintable.NewReader(message.Body)
	default:
		return nil, "", time.Time{}, ErrInvalidMessage
	}
	body, err := io.ReadAll(io.LimitReader(bodyReader, maxSize+1))
	if err != nil || int64(len(body)) > maxSize {
		return nil, "", time.Time{}, ErrInvalidMessage
	}
	var envelope struct {
		Protocol string "json:\"protocol\""
		Version  int    "json:\"version\""
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Protocol != "mido-ercp" || envelope.Version != 1 {
		return nil, "", time.Time{}, ErrInvalidMessage
	}

	from := message.Header.Get("From")
	if parsed, err := mail.ParseAddress(from); err == nil {
		from = parsed.Address
	}
	var receivedAt time.Time
	if date, err := message.Header.Date(); err == nil {
		receivedAt = date
	}
	return body, from, receivedAt, nil
}

var _ mailbox.Receiver = (*Client)(nil)
