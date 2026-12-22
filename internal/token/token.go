// Package token stores Cloudflare Access service token credentials.
package token

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
)

// Credentials is a Cloudflare Access service token pair.
type Credentials struct {
	ClientID     string
	ClientSecret string
}

// ErrNotFound reports that a token is not stored.
var ErrNotFound = errors.New("token not found")

// ErrUnsupported reports that no token backend exists on this platform.
var ErrUnsupported = errors.New("token store is not supported on this platform")

// Store reads and writes named token credentials.
type Store interface {
	Get(name string) (Credentials, error)
	Set(name string, creds Credentials) error
	Delete(name string) error
}

var tokenNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// ValidName reports whether name matches the token name grammar.
func ValidName(name string) bool { return tokenNameRe.MatchString(name) }

// Memory is an in-memory Store for tests and injected use.
type Memory struct {
	mu   sync.RWMutex
	data map[string]Credentials
}

// NewMemory creates an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{data: make(map[string]Credentials)}
}

func (m *Memory) Get(name string) (Credentials, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.data[name]
	if !ok {
		return Credentials{}, ErrNotFound
	}
	return c, nil
}

func (m *Memory) Set(name string, creds Credentials) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[name] = creds
	return nil
}

func (m *Memory) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.data[name]; !ok {
		return ErrNotFound
	}
	delete(m.data, name)
	return nil
}

func validateServiceAndAccount(service, account string) error {
	if !ValidName(service) {
		return fmt.Errorf("unsafe token store service name %q", service)
	}
	if !ValidName(account) {
		return fmt.Errorf("unsafe token store account name %q", account)
	}
	return nil
}
