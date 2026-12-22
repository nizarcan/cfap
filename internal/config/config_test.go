package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseListen(t *testing.T) {
	valid := []struct {
		in   string
		host string
		port int
	}{
		{"8443", "127.0.0.1", 8443},
		{"1", "127.0.0.1", 1},
		{"65535", "127.0.0.1", 65535},
		{"0.0.0.0:9443", "0.0.0.0", 9443},
		{"127.0.0.1:8080", "127.0.0.1", 8080},
		{"[::1]:8080", "::1", 8080},
		{"[::]:8080", "::", 8080},
		{"localhost:8080", "localhost", 8080},
	}
	for _, tc := range valid {
		host, port, err := ParseListen(tc.in)
		if err != nil {
			t.Fatalf("ParseListen(%q) error: %v", tc.in, err)
		}
		if host != tc.host || port != tc.port {
			t.Errorf("ParseListen(%q) = %q, %d; want %q, %d", tc.in, host, port, tc.host, tc.port)
		}
	}
	invalid := []string{
		"", "abc", "127.0.0.1", "0", "65536", "localhost:0", "localhost:70000",
		"999.1.1.1:80", "[::1:80", "[not-ipv6]:80", "::1:80", "127.0.0.1:abc",
	}
	for _, in := range invalid {
		if _, _, err := ParseListen(in); err == nil {
			t.Errorf("ParseListen(%q) succeeded; want error", in)
		}
	}
}

func TestParseUpstream(t *testing.T) {
	cases := []struct {
		in         string
		scheme     string
		host       string
		port       string
		path       string
		hostHeader string
	}{
		{"app.example.com", "https", "app.example.com", "443", "", "app.example.com"},
		{"https://app.example.com", "https", "app.example.com", "443", "", "app.example.com"},
		{"https://app.example.com:443", "https", "app.example.com", "443", "", "app.example.com"},
		{"http://app.example.com:80", "http", "app.example.com", "80", "", "app.example.com"},
		{"http://app.example.com:8080", "http", "app.example.com", "8080", "", "app.example.com:8080"},
		{"https://app.example.com:8443/api", "https", "app.example.com", "8443", "/api/", "app.example.com:8443"},
		{"https://app.example.com/api/", "https", "app.example.com", "443", "/api/", "app.example.com"},
		{"http://[::1]:8080/x", "http", "[::1]", "8080", "/x/", "[::1]:8080"},
		{"https://[::1]", "https", "[::1]", "443", "", "[::1]"},
	}
	for _, tc := range cases {
		ep, err := ParseUpstream(tc.in)
		if err != nil {
			t.Fatalf("ParseUpstream(%q) error: %v", tc.in, err)
		}
		if ep.Scheme != tc.scheme || ep.Host != tc.host || ep.PortString != tc.port ||
			ep.PathPrefix != tc.path || ep.HostHeader != tc.hostHeader {
			t.Errorf("ParseUpstream(%q) = %+v; want scheme=%s host=%s port=%s path=%s hostHeader=%s",
				tc.in, ep, tc.scheme, tc.host, tc.port, tc.path, tc.hostHeader)
		}
	}
	invalid := []string{
		"ftp://app.example.com", "https://", "https://app.example.com:0",
		"https://app.example.com:99999", "https://[::1", "https://host/path\"x",
		"https://host/path$x", "https://host/path{x}",
	}
	for _, in := range invalid {
		if _, err := ParseUpstream(in); err == nil {
			t.Errorf("ParseUpstream(%q) succeeded; want error", in)
		}
	}
}

func TestParseConfig(t *testing.T) {
	input := `
# comment
8443 https://app.example.com work insecure
9000 http://192.0.2.10:3000
127.0.0.1:8443 https://other.example.com - insecure bogus
badline
7000 https://api.example.com:8443/api - insecure
`
	cfg, warnings, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(cfg.Endpoints) != 3 {
		t.Fatalf("got %d endpoints, want 3: %+v", len(cfg.Endpoints), cfg.Endpoints)
	}
	ep := cfg.Endpoints[0]
	if ep.Listen != "8443" || ep.Token != "work" || !ep.Insecure || ep.ListenHost != "127.0.0.1" || ep.Port != 8443 {
		t.Errorf("endpoint 0 = %+v", ep)
	}
	ep = cfg.Endpoints[1]
	if ep.Listen != "9000" || ep.Token != "-" || ep.Insecure || ep.Upstream != "http://192.0.2.10:3000" {
		t.Errorf("endpoint 1 = %+v", ep)
	}
	ep = cfg.Endpoints[2]
	if ep.Listen != "7000" || ep.PathPrefix != "/api/" || ep.HostHeader != "api.example.com:8443" || !ep.Insecure {
		t.Errorf("endpoint 2 = %+v", ep)
	}
	if ep.TargetURL().String() != "https://api.example.com:8443/api/" {
		t.Errorf("TargetURL = %s", ep.TargetURL().String())
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{
		"skipping malformed line: badline",
		"127.0.0.1:8443 listed twice, keeping the first",
		"unknown flag 'bogus' on 127.0.0.1:8443, ignored",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q:\n%s", want, joined)
		}
	}
}

func TestParseConfigFatal(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"bad listen", "notaport https://app.example.com -\n", "invalid listen"},
		{"bad port", "70000 https://app.example.com -\n", "invalid port"},
		{"bad upstream", "8443 ftp://app.example.com -\n", "invalid upstream"},
		{"bad token", "8443 https://app.example.com bad/token\n", "invalid token name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Parse(strings.NewReader(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v; want containing %q", err, tc.want)
			}
		})
	}
}

func TestEnsureTemplateAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "endpoints.conf")
	if err := Ensure(path); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o; want 600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.HasPrefix(content, "# cfap endpoints") {
		t.Errorf("template missing header: %q", content)
	}
	if strings.Contains(content, "\u2014") {
		t.Error("template contains em dash")
	}
	if err := Ensure(path); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	again, _ := os.ReadFile(path)
	if string(again) != content {
		t.Error("Ensure rewrote existing config")
	}
}

func TestAddRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "endpoints.conf")
	if err := Ensure(path); err != nil {
		t.Fatal(err)
	}
	if err := Add(path, AddSpec{Listen: "8443", Upstream: "https://app.example.com", Token: "work", Flags: []string{"insecure"}}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := Add(path, AddSpec{Listen: "9000", Upstream: "http://192.0.2.10:3000"}); err != nil {
		t.Fatalf("Add default token: %v", err)
	}
	cfg, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings: %v", warnings)
	}
	if len(cfg.Endpoints) != 2 {
		t.Fatalf("endpoints = %d; want 2", len(cfg.Endpoints))
	}
	if cfg.Endpoints[0].Token != "work" || !cfg.Endpoints[0].Insecure || cfg.Endpoints[1].Token != "-" {
		t.Errorf("unexpected endpoints: %+v", cfg.Endpoints)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o; want 600", info.Mode().Perm())
	}

	// Duplicate raw and normalized listen tokens are rejected.
	if err := Add(path, AddSpec{Listen: "8443", Upstream: "https://other.example.com"}); err == nil {
		t.Error("duplicate raw Add succeeded")
	}
	if err := Add(path, AddSpec{Listen: "127.0.0.1:8443", Upstream: "https://other.example.com"}); err == nil {
		t.Error("duplicate normalized Add succeeded")
	}
	if err := Add(path, AddSpec{Listen: "bad", Upstream: "https://other.example.com"}); err == nil {
		t.Error("invalid listen Add succeeded")
	}
	if err := Add(path, AddSpec{Listen: "9443", Upstream: "ftp://other.example.com"}); err == nil {
		t.Error("invalid upstream Add succeeded")
	}
	if err := Add(path, AddSpec{Listen: "9443", Upstream: "https://other.example.com", Token: "bad/token"}); err == nil {
		t.Error("invalid token Add succeeded")
	}

	if err := Remove(path, "8443"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	cfg, _, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Endpoints) != 1 || cfg.Endpoints[0].Listen != "9000" {
		t.Errorf("after Remove: %+v", cfg.Endpoints)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "# cfap endpoints") {
		t.Error("Remove dropped comments")
	}
	if err := Remove(path, "8443"); err == nil {
		t.Error("Remove missing succeeded")
	}
	if err := Remove(filepath.Join(dir, "missing.conf"), "8443"); err == nil {
		t.Error("Remove missing file succeeded")
	}
}

func TestAddNormalizedRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "endpoints.conf")
	if err := Add(path, AddSpec{Listen: "8443", Upstream: "https://app.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path, "127.0.0.1:8443"); err != nil {
		t.Fatalf("Remove normalized: %v", err)
	}
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Endpoints) != 0 {
		t.Errorf("endpoints left: %+v", cfg.Endpoints)
	}
}
