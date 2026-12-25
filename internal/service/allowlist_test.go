package service

import (
	"errors"
	"testing"
)

func TestResolveAllowlistedLoopbackService(t *testing.T) {
	registry, err := NewRegistry([]Target{{ID: "ssh-admin", Host: "127.0.0.1", Port: 22}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := registry.Resolve("ssh-admin")
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "127.0.0.1" || got.Port != 22 {
		t.Fatalf("unexpected target: %+v", got)
	}
}

func TestRejectsNonLoopbackTargets(t *testing.T) {
	for _, host := range []string{"192.168.1.1", "10.0.0.1", "example.com", "0.0.0.0"} {
		if _, err := NewRegistry([]Target{{ID: "ssh-admin", Host: host, Port: 22}}); err == nil {
			t.Errorf("expected %q to be rejected", host)
		}
	}
}

func TestRejectsUnknownAndMalformedServiceIDs(t *testing.T) {
	registry, err := NewRegistry([]Target{{ID: "ssh-admin", Host: "::1", Port: 22}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve("admin"); !errors.Is(err, ErrUnknownService) {
		t.Fatalf("expected unknown service error, got %v", err)
	}
	if _, err := NewRegistry([]Target{{ID: "../ssh", Host: "127.0.0.1", Port: 22}}); err == nil {
		t.Fatal("expected malformed service ID to be rejected")
	}
}

func TestRejectsDuplicateIDsAndZeroPort(t *testing.T) {
	_, err := NewRegistry([]Target{
		{ID: "ssh-admin", Host: "127.0.0.1", Port: 22},
		{ID: "ssh-admin", Host: "::1", Port: 22},
	})
	if err == nil {
		t.Fatal("expected duplicate ID to be rejected")
	}
	_, err = NewRegistry([]Target{{ID: "ssh-admin", Host: "127.0.0.1", Port: 0}})
	if err == nil {
		t.Fatal("expected zero port to be rejected")
	}
}
