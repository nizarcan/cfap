//go:build linux

package token

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type linuxStore struct {
	prefix string
	tool   string
}

// New returns the Linux secret-tool (libsecret) token store.
func New(prefix string) (Store, error) {
	tool, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil, fmt.Errorf("secret-tool not found on PATH (install libsecret tools)")
	}
	return &linuxStore{prefix: prefix, tool: tool}, nil
}

func (s *linuxStore) service(name string) string { return s.prefix + name }

func (s *linuxStore) lookup(service, account string) (string, error) {
	cmd := exec.Command(s.tool, "lookup", "service", service, "account", account)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if exitErr.ExitCode() == 1 && strings.TrimSpace(stdout.String()) == "" && strings.TrimSpace(stderr.String()) == "" {
				return "", ErrNotFound
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				return "", fmt.Errorf("secret-tool lookup %s/%s: %w", service, account, err)
			}
			return "", fmt.Errorf("secret-tool lookup %s/%s: %w: %s", service, account, err, msg)
		}
		return "", fmt.Errorf("secret-tool lookup %s/%s: %w", service, account, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (s *linuxStore) Get(name string) (Credentials, error) {
	service := s.service(name)
	id, err := s.lookup(service, "client-id")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	secret, err := s.lookup(service, "client-secret")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	return Credentials{ClientID: id, ClientSecret: secret}, nil
}

func (s *linuxStore) storeField(service, account, value, label string) error {
	cmd := exec.Command(s.tool, "store", "--label="+label, "service", service, "account", account)
	cmd.Stdin = strings.NewReader(value)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return fmt.Errorf("secret-tool store %s/%s: %w", service, account, err)
		}
		return fmt.Errorf("secret-tool store %s/%s: %w: %s", service, account, err, msg)
	}
	got, err := s.lookup(service, account)
	if err != nil {
		return fmt.Errorf("verify secret %s/%s: %w", service, account, err)
	}
	if got != value {
		return fmt.Errorf("secret readback mismatch for %s/%s", service, account)
	}
	return nil
}

func (s *linuxStore) Set(name string, creds Credentials) error {
	service := s.service(name)
	if err := s.storeField(service, "client-id", creds.ClientID, "cfap "+name+" client-id"); err != nil {
		return err
	}
	return s.storeField(service, "client-secret", creds.ClientSecret, "cfap "+name+" client-secret")
}

func (s *linuxStore) Delete(name string) error {
	service := s.service(name)
	for _, account := range []string{"client-id", "client-secret"} {
		cmd := exec.Command(s.tool, "clear", "service", service, "account", account)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(stderr.String()) == "" {
				continue
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				return fmt.Errorf("secret-tool clear %s/%s: %w", service, account, err)
			}
			return fmt.Errorf("secret-tool clear %s/%s: %w: %s", service, account, err, msg)
		}
	}
	return nil
}
