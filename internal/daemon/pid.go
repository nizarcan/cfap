package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/nizarcan/cfap/internal/paths"
)

// PIDPath returns the daemon pid file path under stateDir.
func PIDPath(stateDir string) string {
	return paths.Paths{StateDir: stateDir}.PIDFile()
}

// WritePID writes the daemon pid file with 0600 permissions.
func WritePID(stateDir string, pid int) error {
	p := paths.Paths{StateDir: stateDir}
	if err := p.EnsureStateDirs(); err != nil {
		return err
	}
	path := p.PIDFile()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cfap-pid-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(strconv.Itoa(pid) + "\n"); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// ReadPID reads the pid file.
func ReadPID(stateDir string) (int, error) {
	data, err := os.ReadFile(PIDPath(stateDir))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("invalid pid file %s", PIDPath(stateDir))
	}
	return pid, nil
}

// RemovePID deletes the pid file, ignoring a missing file.
func RemovePID(stateDir string) error {
	err := os.Remove(PIDPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ProcessAlive reports whether a process with pid exists.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Running returns the pid from the pid file if that process is alive.
func Running(stateDir string) (int, bool) {
	pid, err := ReadPID(stateDir)
	if err != nil {
		return 0, false
	}
	if !ProcessAlive(pid) {
		return 0, false
	}
	return pid, true
}

// SignalReload sends SIGHUP to a running daemon.
func SignalReload(stateDir string) (int, error) {
	pid, ok := Running(stateDir)
	if !ok {
		return 0, errors.New("cfap is not running")
	}
	if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
		return 0, err
	}
	return pid, nil
}
