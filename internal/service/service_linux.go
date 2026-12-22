//go:build linux

package service

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nizarcan/cfap/internal/paths"
)

func unitDir() string {
	return filepath.Join(paths.ConfigHome(), "systemd", "user")
}

func unitPath(label string) (string, error) {
	if !ValidLabel(label) {
		return "", fmt.Errorf("invalid service label %q", label)
	}
	return filepath.Join(unitDir(), label+".service"), nil
}

func systemctlBin() (string, error) {
	bin, err := exec.LookPath("systemctl")
	if err != nil {
		return "", fmt.Errorf("systemctl not found (systemd user session required)")
	}
	return bin, nil
}

func runSystemctl(bin string, args ...string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func systemctlError(action string, err error, stderr string) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		return fmt.Errorf("systemctl %s: %w", action, err)
	}
	return fmt.Errorf("systemctl %s: %w: %s", action, err, msg)
}

// Install writes the systemd user unit, reloads systemd, and enables it.
func Install(opts Options) error {
	if _, err := normalizeOptions(opts); err != nil {
		return err
	}
	content, err := RenderSystemdUnit(opts)
	if err != nil {
		return err
	}
	bin, err := systemctlBin()
	if err != nil {
		return err
	}
	path, err := unitPath(opts.Label)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cfap-unit-*")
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
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false

	if _, stderr, err := runSystemctl(bin, "--user", "daemon-reload"); err != nil {
		return systemctlError("daemon-reload", err, stderr)
	}
	unit := opts.Label + ".service"
	if _, stderr, err := runSystemctl(bin, "--user", "enable", "--now", unit); err != nil {
		return systemctlError("enable --now", err, stderr)
	}
	return nil
}

// Uninstall disables the unit, removes the file, and reloads systemd.
func Uninstall(label string) error {
	path, err := unitPath(label)
	if err != nil {
		return err
	}
	bin, err := systemctlBin()
	if err != nil {
		return err
	}
	unit := label + ".service"
	_, _, _ = runSystemctl(bin, "--user", "disable", "--now", unit)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, stderr, err := runSystemctl(bin, "--user", "daemon-reload"); err != nil {
		return systemctlError("daemon-reload", err, stderr)
	}
	return nil
}

// Status queries systemctl show for load state, active state, and pid.
func Status(label string) (AgentStatus, error) {
	if !ValidLabel(label) {
		return AgentStatus{}, fmt.Errorf("invalid service label %q", label)
	}
	bin, err := systemctlBin()
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(unitDir(), label+".service")); errors.Is(statErr, os.ErrNotExist) {
			return AgentStatus{State: StateNotInstalled}, nil
		}
		return AgentStatus{}, err
	}
	unit := label + ".service"
	stdout, stderr, err := runSystemctl(bin, "--user", "show", unit,
		"--property=LoadState", "--property=ActiveState", "--property=MainPID")
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(unitDir(), unit)); errors.Is(statErr, os.ErrNotExist) {
			return AgentStatus{State: StateNotInstalled}, nil
		}
		return AgentStatus{}, systemctlError("show", err, stderr)
	}
	props := make(map[string]string)
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			props[k] = v
		}
	}
	loadState := props["LoadState"]
	if loadState == "" || loadState == "not-found" {
		return AgentStatus{State: StateNotInstalled}, nil
	}
	pid, _ := strconv.Atoi(props["MainPID"])
	if props["ActiveState"] == "active" {
		return AgentStatus{State: StateRunning, PID: pid}, nil
	}
	return AgentStatus{State: StateLoaded}, nil
}

// Start starts the installed unit.
func Start(label string) error {
	if !ValidLabel(label) {
		return fmt.Errorf("invalid service label %q", label)
	}
	bin, err := systemctlBin()
	if err != nil {
		return err
	}
	if _, stderr, err := runSystemctl(bin, "--user", "start", label+".service"); err != nil {
		return systemctlError("start", err, stderr)
	}
	return nil
}
