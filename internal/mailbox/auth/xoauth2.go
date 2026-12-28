package auth

import (
	"errors"
	"net/smtp"
	"strings"
)

var ErrXOAUTH2Unavailable = errors.New("XOAUTH2 is not available over a verified TLS connection")

// XOAUTH2 holds short-lived credentials for one authentication attempt.
// Callers must obtain tokens from a provider-specific TokenSource and must
// never log this value or its initial response.
type XOAUTH2 struct {
	username string
	token    string
}

func NewXOAUTH2(username, token string) (*XOAUTH2, error) {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("XOAUTH2 username and access token are required")
	}
	if strings.ContainsAny(username, "\r\n\x01") || strings.ContainsAny(token, "\r\n\x01") {
		return nil, errors.New("XOAUTH2 credentials contain invalid control characters")
	}
	return &XOAUTH2{username: username, token: token}, nil
}

func (a *XOAUTH2) initialResponse() []byte {
	return []byte("user=" + a.username + "\x01auth=Bearer " + a.token + "\x01\x01")
}

// Start implements the SASL client interface used by go-imap.
func (a *XOAUTH2) Start() (string, []byte, error) {
	return "XOAUTH2", a.initialResponse(), nil
}

// Next implements the SASL client interface. Servers send an error challenge
// after a rejected initial response; XOAUTH2 requires an empty response.
func (a *XOAUTH2) Next(_ []byte) ([]byte, error) {
	return []byte{}, nil
}

// SMTP returns a net/smtp Auth wrapper sharing the same short-lived token.
func (a *XOAUTH2) SMTP() smtp.Auth {
	return smtpXOAUTH2{credentials: a}
}

type smtpXOAUTH2 struct {
	credentials *XOAUTH2
}

func (a smtpXOAUTH2) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server == nil || !server.TLS || !hasMechanism(server.Auth, "XOAUTH2") {
		return "", nil, ErrXOAUTH2Unavailable
	}
	return "XOAUTH2", a.credentials.initialResponse(), nil
}

func (smtpXOAUTH2) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		// net/smtp calls Next once more after the final 235 response with
		// more=false. Returning nil,nil is the successful end of SASL auth.
		return nil, nil
	}
	// A 334 challenge after a rejected XOAUTH2 response requires an empty
	// response to terminate the mechanism without echoing credentials.
	return []byte{}, nil
}

func hasMechanism(mechanisms []string, want string) bool {
	for _, mechanism := range mechanisms {
		if strings.EqualFold(mechanism, want) {
			return true
		}
	}
	return false
}
