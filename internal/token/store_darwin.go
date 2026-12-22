//go:build darwin

package token

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const securityPath = "/usr/bin/security"

type darwinStore struct {
	prefix string
}

// New returns the macOS Keychain token store.
func New(prefix string) (Store, error) {
	return &darwinStore{prefix: prefix}, nil
}

func (s *darwinStore) service(name string) string { return s.prefix + name }

func securityError(cmd string, service, account string, err error, stderr string) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		return fmt.Errorf("%s %s/%s: %w", cmd, service, account, err)
	}
	return fmt.Errorf("%s %s/%s: %w: %s", cmd, service, account, err, msg)
}

func (s *darwinStore) getField(service, account string) (string, error) {
	cmd := exec.Command(securityPath, "find-generic-password", "-s", service, "-a", account, "-w")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
			return "", ErrNotFound
		}
		return "", securityError("security find-generic-password", service, account, err, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

func (s *darwinStore) Get(name string) (Credentials, error) {
	service := s.service(name)
	if err := validateServiceAndAccount(service, "client-id"); err != nil {
		return Credentials{}, err
	}
	id, err := s.getField(service, "client-id")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	secret, err := s.getField(service, "client-secret")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	return Credentials{ClientID: id, ClientSecret: secret}, nil
}

func (s *darwinStore) setField(service, account, value string) error {
	script, err := securityAddCommand(service, account, value)
	if err != nil {
		return err
	}
	cmd := exec.Command(securityPath, "-i")
	cmd.Stdin = strings.NewReader(script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return securityError("security add-generic-password", service, account, err, stderr.String())
	}
	got, err := s.getField(service, account)
	if err != nil {
		return fmt.Errorf("verify Keychain item %s/%s: %w", service, account, err)
	}
	if got != value {
		return fmt.Errorf("Keychain readback mismatch for %s/%s", service, account)
	}
	return nil
}

func (s *darwinStore) Set(name string, creds Credentials) error {
	service := s.service(name)
	if err := validateServiceAndAccount(service, "client-id"); err != nil {
		return err
	}
	if err := s.setField(service, "client-id", creds.ClientID); err != nil {
		return err
	}
	return s.setField(service, "client-secret", creds.ClientSecret)
}

func (s *darwinStore) Delete(name string) error {
	service := s.service(name)
	if err := validateServiceAndAccount(service, "client-id"); err != nil {
		return err
	}
	for _, account := range []string{"client-id", "client-secret"} {
		cmd := exec.Command(securityPath, "delete-generic-password", "-s", service, "-a", account)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
				continue
			}
			return securityError("security delete-generic-password", service, account, err, stderr.String())
		}
	}
	return nil
}
