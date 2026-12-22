//go:build darwin

package service

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var plistPIDRe = regexp.MustCompile(`(?m)^\s*pid = ([0-9]+)\s*$`)

func plistPath(label string) (string, error) {
	if !ValidLabel(label) {
		return "", fmt.Errorf("invalid service label %q", label)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), nil
}

func launchTarget(label string) string {
	return fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
}

func runLaunchctl(args ...string) (string, string, error) {
	bin, err := exec.LookPath("launchctl")
	if err != nil {
		return "", "", fmt.Errorf("launchctl not found: %w", err)
	}
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stdout.String(), stderr.String(), err
}

func launchctlLoaded(label string) bool {
	_, _, err := runLaunchctl("print", launchTarget(label))
	return err == nil
}

// Install writes the LaunchAgent plist and bootstraps it.
func Install(opts Options) error {
	if _, err := normalizeOptions(opts); err != nil {
		return err
	}
	content, err := RenderPlist(opts)
	if err != nil {
		return err
	}
	path, err := plistPath(opts.Label)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cfap-plist-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if plutil, err := exec.LookPath("plutil"); err == nil {
		cmd := exec.Command(plutil, "-lint", "-s", tmpName)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return fmt.Errorf("generated plist is invalid: %s", msg)
			}
			return fmt.Errorf("generated plist is invalid: %w", err)
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false

	if launchctlLoaded(opts.Label) {
		_, _, _ = runLaunchctl("bootout", launchTarget(opts.Label))
	}
	var lastErr error
	var lastStderr string
	for attempt := 0; attempt < 5; attempt++ {
		_, stderr, err := runLaunchctl("bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), path)
		if err == nil {
			return nil
		}
		lastErr = err
		lastStderr = strings.TrimSpace(stderr)
		time.Sleep(500 * time.Millisecond)
	}
	if lastStderr != "" {
		return fmt.Errorf("launchctl bootstrap failed for %s: %w: %s", path, lastErr, lastStderr)
	}
	return fmt.Errorf("launchctl bootstrap failed for %s: %w", path, lastErr)
}

// Uninstall boots out the agent and removes the plist.
func Uninstall(label string) error {
	path, err := plistPath(label)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("launchctl"); err != nil {
		return fmt.Errorf("launchctl not found: %w", err)
	}
	if launchctlLoaded(label) {
		_, _, _ = runLaunchctl("bootout", launchTarget(label))
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Status queries launchctl print for the agent and its pid.
func Status(label string) (AgentStatus, error) {
	if !ValidLabel(label) {
		return AgentStatus{}, fmt.Errorf("invalid service label %q", label)
	}
	stdout, _, err := runLaunchctl("print", launchTarget(label))
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return AgentStatus{State: StateNotInstalled}, nil
		}
		return AgentStatus{}, err
	}
	if m := plistPIDRe.FindStringSubmatch(stdout); m != nil {
		if pid, convErr := strconv.Atoi(m[1]); convErr == nil && pid > 0 {
			return AgentStatus{State: StateRunning, PID: pid}, nil
		}
	}
	return AgentStatus{State: StateLoaded}, nil
}

// Start kicks the loaded agent.
func Start(label string) error {
	if !ValidLabel(label) {
		return fmt.Errorf("invalid service label %q", label)
	}
	_, stderr, err := runLaunchctl("kickstart", launchTarget(label))
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg != "" {
			return fmt.Errorf("launchctl kickstart failed: %w: %s", err, msg)
		}
		return fmt.Errorf("launchctl kickstart failed: %w", err)
	}
	return nil
}
