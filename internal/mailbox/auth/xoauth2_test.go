package auth

import (
	"errors"
	"net/smtp"
	"testing"
)

func TestSASLInitialResponse(t *testing.T) {
	client, err := NewXOAUTH2("device@example.invalid", "test-access-token")
	if err != nil {
		t.Fatal(err)
	}
	mechanism, response, err := client.Start()
	if err != nil {
		t.Fatal(err)
	}
	if mechanism != "XOAUTH2" {
		t.Fatalf("mechanism = %q", mechanism)
	}
	want := "user=device@example.invalid\x01auth=Bearer test-access-token\x01\x01"
	if string(response) != want {
		t.Fatalf("initial response mismatch")
	}
}

func TestSASLChallengeGetsEmptyResponse(t *testing.T) {
	client, err := NewXOAUTH2("device@example.invalid", "test-access-token")
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Next([]byte("server-error-challenge"))
	if err != nil {
		t.Fatal(err)
	}
	if len(response) != 0 {
		t.Fatalf("challenge response must be empty")
	}
}

func TestSMTPRequiresTLSAndXOAUTH2Capability(t *testing.T) {
	client, err := NewXOAUTH2("device@example.invalid", "test-access-token")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		server *smtp.ServerInfo
	}{
		{name: "nil server"},
		{name: "no TLS", server: &smtp.ServerInfo{Name: "smtp.example.invalid", Auth: []string{"XOAUTH2"}}},
		{name: "no mechanism", server: &smtp.ServerInfo{Name: "smtp.example.invalid", TLS: true, Auth: []string{"PLAIN"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := client.SMTP().Start(test.server)
			if !errors.Is(err, ErrXOAUTH2Unavailable) {
				t.Fatalf("expected TLS/capability error, got %v", err)
			}
		})
	}
}

func TestSMTPXOAUTH2Start(t *testing.T) {
	client, err := NewXOAUTH2("device@example.invalid", "test-access-token")
	if err != nil {
		t.Fatal(err)
	}
	mechanism, response, err := client.SMTP().Start(&smtp.ServerInfo{
		Name: "smtp.example.invalid",
		TLS:  true,
		Auth: []string{"PLAIN", "XOAUTH2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if mechanism != "XOAUTH2" || len(response) == 0 {
		t.Fatalf("unexpected SMTP auth start: mechanism=%q response length=%d", mechanism, len(response))
	}
}

func TestRejectsControlCharactersInCredentials(t *testing.T) {
	if _, err := NewXOAUTH2("device@example.invalid", "token\r\nAUTH PLAIN"); err == nil {
		t.Fatal("expected control characters to be rejected")
	}
}

func TestSMTPXOAUTH2NextHandlesFinalSuccess(t *testing.T) {
	client, err := NewXOAUTH2("device@example.invalid", "test-access-token")
	if err != nil {
		t.Fatal(err)
	}

	response, err := client.SMTP().Next(nil, false)
	if err != nil {
		t.Fatalf("final SMTP success should not be an error: %v", err)
	}
	if response != nil {
		t.Fatalf("final SMTP success response = %v, want nil", response)
	}

	response, err = client.SMTP().Next([]byte("server-error"), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(response) != 0 {
		t.Fatalf("XOAUTH2 challenge response must be empty, got %d bytes", len(response))
	}
}
