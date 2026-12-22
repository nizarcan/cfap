package service

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleOptions() Options {
	return Options{
		Label:          "local.cfap",
		Executable:     "/usr/local/bin/cfap",
		ConfigPath:     "/home/user/.config/cfap/endpoints.conf",
		StateDir:       "/home/user/.local/state/cfap",
		KeychainPrefix: "cf-access-",
		CABundle:       "/etc/certs/custom.pem",
		LogFile:        "/home/user/.local/state/cfap/logs/cfap.log",
	}
}

func TestRenderPlist(t *testing.T) {
	opts := sampleOptions()
	opts.ConfigPath = "/home/a&b/<conf>/endpoints.conf"
	opts.CABundle = "/etc/ca\"bundle\".pem"
	out, err := RenderPlist(opts)
	if err != nil {
		t.Fatalf("RenderPlist: %v", err)
	}
	for _, want := range []string{
		"<key>Label</key><string>local.cfap</string>",
		"<key>ProgramArguments</key>",
		"<string>/usr/local/bin/cfap</string>",
		"<string>run</string>",
		"<key>PATH</key><string>/usr/bin:/bin:/usr/sbin:/sbin</string>",
		"<key>CFAP_CONFIG</key><string>/home/a&amp;b/&lt;conf&gt;/endpoints.conf</string>",
		"<key>CFAP_STATE_DIR</key><string>/home/user/.local/state/cfap</string>",
		"<key>CFAP_KEYCHAIN_PREFIX</key><string>cf-access-</string>",
		"<key>CFAP_CA_BUNDLE</key><string>/etc/ca&#34;bundle&#34;.pem</string>",
		"<key>CFAP_LABEL</key><string>local.cfap</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>",
		"<key>ThrottleInterval</key><integer>30</integer>",
		"<key>ProcessType</key><string>Background</string>",
		"<key>StandardOutPath</key><string>/home/user/.local/state/cfap/logs/cfap.log</string>",
		"<key>StandardErrorPath</key><string>/home/user/.local/state/cfap/logs/cfap.log</string>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plist missing %q\n%s", want, out)
		}
	}
	dec := xml.NewDecoder(strings.NewReader(out))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("plist is not well-formed XML: %v\n%s", err, out)
		}
	}
}

func TestRenderPlistWithoutCABundle(t *testing.T) {
	opts := sampleOptions()
	opts.CABundle = ""
	opts.LogFile = ""
	out, err := RenderPlist(opts)
	if err != nil {
		t.Fatalf("RenderPlist: %v", err)
	}
	if strings.Contains(out, "CFAP_CA_BUNDLE") {
		t.Error("CFAP_CA_BUNDLE emitted when unset")
	}
	if !strings.Contains(out, "<key>StandardOutPath</key><string>/home/user/.local/state/cfap/logs/cfap.log</string>") {
		t.Errorf("default log path missing:\n%s", out)
	}
}

func TestRenderSystemdUnit(t *testing.T) {
	opts := sampleOptions()
	out, err := RenderSystemdUnit(opts)
	if err != nil {
		t.Fatalf("RenderSystemdUnit: %v", err)
	}
	for _, want := range []string{
		"[Unit]",
		"Description=cfap local reverse proxy",
		"[Service]",
		"Type=simple",
		"ExecStart=/usr/local/bin/cfap run",
		"ExecReload=/bin/kill -HUP $MAINPID",
		"Restart=on-failure",
		"RestartSec=30",
		"NoNewPrivileges=yes",
		"PrivateTmp=yes",
		"UMask=0077",
		`Environment="CFAP_CONFIG=/home/user/.config/cfap/endpoints.conf"`,
		`Environment="CFAP_STATE_DIR=/home/user/.local/state/cfap"`,
		`Environment="CFAP_KEYCHAIN_PREFIX=cf-access-"`,
		`Environment="CFAP_CA_BUNDLE=/etc/certs/custom.pem"`,
		`Environment="CFAP_LABEL=local.cfap"`,
		"StandardOutput=append:/home/user/.local/state/cfap/logs/cfap.log",
		"StandardError=append:/home/user/.local/state/cfap/logs/cfap.log",
		"[Install]",
		"WantedBy=default.target",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("unit missing %q\n%s", want, out)
		}
	}
	opts.CABundle = ""
	out, err = RenderSystemdUnit(opts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "CFAP_CA_BUNDLE") {
		t.Error("CFAP_CA_BUNDLE emitted when unset")
	}
	opts.Executable = "/opt/my app/cfap"
	opts.ConfigPath = "/tmp/a b/%h/endpoints.conf"
	out, err = RenderSystemdUnit(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `ExecStart="/opt/my app/cfap" run`) {
		t.Errorf("quoted ExecStart missing:\n%s", out)
	}
	if !strings.Contains(out, `Environment="CFAP_CONFIG=/tmp/a b/%%h/endpoints.conf"`) {
		t.Errorf("escaped environment value missing:\n%s", out)
	}
}

func TestRenderValidation(t *testing.T) {
	opts := sampleOptions()
	opts.Label = "../bad"
	if _, err := RenderPlist(opts); err == nil {
		t.Error("RenderPlist accepted invalid label")
	}
	if _, err := RenderSystemdUnit(opts); err == nil {
		t.Error("RenderSystemdUnit accepted invalid label")
	}
	opts = sampleOptions()
	opts.Executable = ""
	if _, err := RenderPlist(opts); err == nil {
		t.Error("RenderPlist accepted empty executable")
	}
	if _, err := RenderSystemdUnit(opts); err == nil {
		t.Error("RenderSystemdUnit accepted empty executable")
	}
}

func TestResolveExecutable(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realExe := filepath.Join(realDir, "cfap")
	if err := os.WriteFile(realExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(binDir, "cfap")
	if err := os.Symlink(realExe, link); err != nil {
		t.Fatal(err)
	}

	got, err := resolveExecutable(link, func(string) (string, error) {
		t.Fatal("lookPath should not be called for a path with a separator")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Errorf("resolveExecutable(link) = %q; want stable symlink %q", got, link)
	}

	got, err = resolveExecutable("cfap", func(name string) (string, error) {
		if name != "cfap" {
			t.Fatalf("lookPath called with %q", name)
		}
		return link, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Errorf("resolveExecutable(PATH) = %q; want %q", got, link)
	}

	if _, err := resolveExecutable("missing", func(string) (string, error) {
		return "", os.ErrNotExist
	}); err == nil {
		t.Error("resolveExecutable succeeded when lookPath failed")
	}
	if _, err := resolveExecutable("", func(string) (string, error) { return "", nil }); err == nil {
		t.Error("resolveExecutable accepted empty arg0")
	}
}
