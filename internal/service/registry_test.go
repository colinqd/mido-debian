package service

import (
	"errors"
	"reflect"
	"testing"
)

func TestRegistryResolvesOnlyExplicitLoopbackTargets(t *testing.T) {
	registry, err := NewRegistry([]Target{
		{ID: "ssh-admin", Host: "127.0.0.1", Port: 22},
		{ID: "health", Host: "::1", Port: 8080},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := registry.Resolve("ssh-admin")
	if err != nil || got.Host != "127.0.0.1" || got.Port != 22 {
		t.Fatalf("Resolve() = %+v, %v", got, err)
	}
	if _, err := registry.Resolve("unlisted"); !errors.Is(err, ErrUnknownService) {
		t.Fatalf("unknown service error = %v", err)
	}
	if want := []string{"health", "ssh-admin"}; !reflect.DeepEqual(registry.IDs(), want) {
		t.Fatalf("IDs() = %v, want %v", registry.IDs(), want)
	}
}

func TestRegistryRejectsNonLoopbackAndHostnameTargets(t *testing.T) {
	for _, host := range []string{"192.168.1.10", "0.0.0.0", "example.com", "localhost", "::"} {
		if _, err := NewRegistry([]Target{{ID: "service", Host: host, Port: 1234}}); err == nil {
			t.Errorf("NewRegistry accepted non-loopback or non-literal host %q", host)
		}
	}
}

func TestRegistryRejectsInvalidAndDuplicateTargets(t *testing.T) {
	tests := []struct {
		name    string
		targets []Target
	}{
		{name: "invalid id", targets: []Target{{ID: "SSH ADMIN", Host: "127.0.0.1", Port: 22}}},
		{name: "invalid port", targets: []Target{{ID: "ssh", Host: "127.0.0.1", Port: 0}}},
		{name: "duplicate id", targets: []Target{{ID: "ssh", Host: "127.0.0.1", Port: 22}, {ID: "ssh", Host: "::1", Port: 22}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewRegistry(test.targets); err == nil {
				t.Fatal("NewRegistry unexpectedly accepted invalid targets")
			}
		})
	}
}


func TestNilRegistryLookupFailsClosed(t *testing.T) {
	var registry *Registry
	if _, err := registry.Resolve("ssh"); !errors.Is(err, ErrUnknownService) {
		t.Fatalf("nil registry error = %v", err)
	}
}
