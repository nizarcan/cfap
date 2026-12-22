package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveEnv(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "custom.conf")
	state := filepath.Join(dir, "state")
	t.Setenv("CFAP_CONFIG", cfg)
	t.Setenv("CFAP_STATE_DIR", state)
	t.Setenv("CFAP_LABEL", "test.label")
	t.Setenv("CFAP_KEYCHAIN_PREFIX", "test-")
	t.Setenv("CFAP_CA_BUNDLE", "/tmp/ca.pem")
	p := Resolve()
	if p.ConfigFile != cfg || p.StateDir != state || p.Label != "test.label" ||
		p.KeychainPrefix != "test-" || p.CABundle != "/tmp/ca.pem" {
		t.Fatalf("Resolve = %+v", p)
	}
	if p.RunDir() != filepath.Join(state, "run") ||
		p.LogsDir() != filepath.Join(state, "logs") ||
		p.PIDFile() != filepath.Join(state, "run", "cfap.pid") ||
		p.LogFile() != filepath.Join(state, "logs", "cfap.log") {
		t.Fatalf("derived paths wrong: %+v", p)
	}
}

func TestResolveDefaultsAndXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CFAP_CONFIG", "")
	t.Setenv("CFAP_STATE_DIR", "")
	t.Setenv("CFAP_LABEL", "")
	t.Setenv("CFAP_KEYCHAIN_PREFIX", "")
	t.Setenv("CFAP_CA_BUNDLE", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	p := Resolve()
	if p.ConfigFile != filepath.Join(home, ".config", "cfap", "endpoints.conf") {
		t.Errorf("ConfigFile = %s", p.ConfigFile)
	}
	if p.StateDir != filepath.Join(home, ".local", "state", "cfap") {
		t.Errorf("StateDir = %s", p.StateDir)
	}
	if p.Label != "local.cfap" || p.KeychainPrefix != "cf-access-" || p.CABundle != "" {
		t.Errorf("defaults = %+v", p)
	}

	xdgCfg := filepath.Join(home, "xdg-config")
	xdgState := filepath.Join(home, "xdg-state")
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	p = Resolve()
	if p.ConfigFile != filepath.Join(xdgCfg, "cfap", "endpoints.conf") {
		t.Errorf("ConfigFile XDG = %s", p.ConfigFile)
	}
	if p.StateDir != filepath.Join(xdgState, "cfap") {
		t.Errorf("StateDir XDG = %s", p.StateDir)
	}
}

func TestEnsureStateDirsAndLog(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	p := Paths{StateDir: state}
	if err := p.EnsureLogFile(); err != nil {
		t.Fatalf("EnsureLogFile: %v", err)
	}
	for _, dir := range []string{state, p.LogsDir(), p.RunDir()} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %o; want 700", dir, info.Mode().Perm())
		}
	}
	info, err := os.Stat(p.LogFile())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("log mode = %o; want 600", info.Mode().Perm())
	}
}
