package service

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
)

var (
	ErrUnknownService = errors.New("service is not allowlisted")
	serviceIDPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
)

// Target maps a stable service identifier to a loopback-only local endpoint.
// Remote peers never supply hostnames or arbitrary destination addresses.
type Target struct {
	ID   string
	Host string
	Port uint16
}

type Registry struct {
	targets map[string]Target
}

func NewRegistry(targets []Target) (*Registry, error) {
	registry := &Registry{targets: make(map[string]Target, len(targets))}
	for _, target := range targets {
		if !serviceIDPattern.MatchString(target.ID) {
			return nil, fmt.Errorf("invalid service ID %q", target.ID)
		}
		ip := net.ParseIP(target.Host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("service %q must target a loopback IP address", target.ID)
		}
		if target.Port == 0 {
			return nil, fmt.Errorf("service %q has invalid port", target.ID)
		}
		if _, exists := registry.targets[target.ID]; exists {
			return nil, fmt.Errorf("duplicate service ID %q", target.ID)
		}
		registry.targets[target.ID] = target
	}
	return registry, nil
}

func (r *Registry) Resolve(id string) (Target, error) {
	if r == nil {
		return Target{}, ErrUnknownService
	}
	target, ok := r.targets[id]
	if !ok {
		return Target{}, fmt.Errorf("%w: %s", ErrUnknownService, id)
	}
	return target, nil
}

func (r *Registry) IDs() []string {
	if r == nil {
		return nil
	}
	ids := make([]string, 0, len(r.targets))
	for id := range r.targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
