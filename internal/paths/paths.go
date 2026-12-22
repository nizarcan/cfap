// Package paths resolves cfap's configuration and state locations.
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// Paths holds the resolved configuration and state layout.
type Paths struct {
	ConfigFile     string
	StateDir       string
	Label          string
	KeychainPrefix string
	CABundle       string
}

// Resolve computes the layout from CFAP_* and XDG environment variables.
func Resolve() Paths {
	configFile := os.Getenv("CFAP_CONFIG")
	if configFile == "" {
		configFile = filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "cfap", "endpoints.conf")
	}
	stateDir := os.Getenv("CFAP_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "cfap")
	}
	label := os.Getenv("CFAP_LABEL")
	if label == "" {
		label = "local.cfap"
	}
	prefix := os.Getenv("CFAP_KEYCHAIN_PREFIX")
	if prefix == "" {
		prefix = "cf-access-"
	}
	return Paths{
		ConfigFile:     Expand(configFile),
		StateDir:       Expand(stateDir),
		Label:          label,
		KeychainPrefix: prefix,
		CABundle:       Expand(os.Getenv("CFAP_CA_BUNDLE")),
	}
}

// RunDir holds runtime files such as the pid file.
func (p Paths) RunDir() string { return filepath.Join(p.StateDir, "run") }

// LogsDir holds service logs.
func (p Paths) LogsDir() string { return filepath.Join(p.StateDir, "logs") }

// PIDFile is the daemon pid file.
func (p Paths) PIDFile() string { return filepath.Join(p.RunDir(), "cfap.pid") }

// LogFile is the daemon log file.
func (p Paths) LogFile() string { return filepath.Join(p.LogsDir(), "cfap.log") }

// EnsureStateDirs creates the state directories with 0700 permissions.
func (p Paths) EnsureStateDirs() error {
	for _, dir := range []string{p.StateDir, p.LogsDir(), p.RunDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// EnsureLogFile creates the log file with 0600 permissions if needed.
func (p Paths) EnsureLogFile() error {
	if err := p.EnsureStateDirs(); err != nil {
		return err
	}
	f, err := os.OpenFile(p.LogFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Home returns the user's home directory, or "/" if it cannot be resolved.
func Home() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return "/"
}

// Expand replaces a leading "~" with the home directory.
func Expand(p string) string {
	if p == "~" {
		return Home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(Home(), p[2:])
	}
	return p
}

// ConfigHome returns XDG_CONFIG_HOME or ~/.config.
func ConfigHome() string {
	return xdg("XDG_CONFIG_HOME", ".config")
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(Home(), fallback)
}
