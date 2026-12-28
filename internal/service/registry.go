// Package service maps symbolic service IDs to explicitly configured local TCP targets.
package service

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
)

var ErrUnknownService = errors.New("service ID is not configured")

type Target struct {
	ID   string `json:"id"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type Registry struct {
	targets map[string]Target
}

func NewRegistry(targets []Target) (*Registry, error) {
	registry := &Registry{targets: make(map[string]Target, len(targets))}
	for _, target := range targets {
		if !validServiceID(target.ID) {
			return nil, fmt.Errorf("service ID %q is invalid", target.ID)
		}
		ip := net.ParseIP(strings.TrimSpace(target.Host))
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("service %q target host must be a literal loopback IP address", target.ID)
		}
		if target.Port < 1 || target.Port > 65535 {
			return nil, fmt.Errorf("service %q target port is outside 1..65535", target.ID)
		}
		if _, exists := registry.targets[target.ID]; exists {
			return nil, fmt.Errorf("duplicate service target %q", target.ID)
		}
		target.Host = ip.String()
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
		return Target{}, ErrUnknownService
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

func validServiceID(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}
