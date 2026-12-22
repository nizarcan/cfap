package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/paths"
	"github.com/nizarcan/cfap/internal/token"
)

func setupCLIEnv(t *testing.T) paths.Paths {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config", "endpoints.conf")
	state := filepath.Join(dir, "state")
	t.Setenv("HOME", dir)
	t.Setenv("CFAP_CONFIG", cfg)
	t.Setenv("CFAP_STATE_DIR", state)
	t.Setenv("CFAP_LABEL", "local.cfap.test")
	t.Setenv("CFAP_KEYCHAIN_PREFIX", "test-")
	t.Setenv("CFAP_CA_BUNDLE", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "xdg-state"))
	return paths.Resolve()
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, strings.NewReader(stdin))
	return code, out.String(), errOut.String()
}

func TestVersionHelpAndUnknown(t *testing.T) {
	setupCLIEnv(t)
	code, out, errOut := runCLI(t, "", "version")
	if code != 0 || strings.TrimSpace(out) != "cfap "+version || errOut != "" {
		t.Errorf("version: code=%d out=%q err=%q", code, out, errOut)
	}
	for _, arg := range []string{"help", "-h", "--help"} {
		code, out, _ = runCLI(t, "", arg)
		if code != 0 || !strings.Contains(out, "usage: cfap") || !strings.Contains(out, "token set") {
			t.Errorf("%s: code=%d out=%q", arg, code, out)
		}
	}
	code, out, _ = runCLI(t, "")
	if code != 0 || !strings.Contains(out, "usage: cfap") {
		t.Errorf("no args: code=%d out=%q", code, out)
	}
	code, _, errOut = runCLI(t, "", "bogus")
	if code != 1 || !strings.Contains(errOut, "usage: cfap") {
		t.Errorf("unknown: code=%d err=%q", code, errOut)
	}
}

func TestCLIAddListStatusApplyRm(t *testing.T) {
	p := setupCLIEnv(t)
	port := freeTCPPort(t)
	listen := strconv.Itoa(port)

	code, out, errOut := runCLI(t, "", "add", listen, "http://example.com", "-")
	if code != 0 {
		t.Fatalf("add: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "config valid; agent not installed") {
		t.Errorf("add out = %q", out)
	}
	info, err := os.Stat(p.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o; want 600", info.Mode().Perm())
	}

	code, out, _ = runCLI(t, "", "list")
	if code != 0 || !strings.Contains(out, "LISTEN") || !strings.Contains(out, listen) || !strings.Contains(out, "no token") {
		t.Errorf("list: code=%d out=%q", code, out)
	}

	code, _, errOut = runCLI(t, "", "add", listen, "http://example.com", "-")
	if code != 1 || !strings.Contains(errOut, "already listens") {
		t.Errorf("duplicate add: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "add", "bad", "http://example.com", "-")
	if code != 1 || !strings.Contains(errOut, "invalid listen") {
		t.Errorf("bad listen add: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "add", "19999", "ftp://example.com", "-")
	if code != 1 || !strings.Contains(errOut, "invalid upstream") {
		t.Errorf("bad upstream add: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, "", "add", "19998", "http://example.com", "bad/token")
	if code != 1 || !strings.Contains(errOut, "invalid token name") {
		t.Errorf("bad token add: code=%d err=%q", code, errOut)
	}

	code, out, _ = runCLI(t, "", "apply")
	if code != 0 || !strings.Contains(out, "config valid; agent not installed") {
		t.Errorf("apply: code=%d out=%q", code, out)
	}

	code, out, _ = runCLI(t, "", "status")
	if code != 0 || !strings.Contains(out, p.ConfigFile) || !strings.Contains(out, p.StateDir) ||
		!strings.Contains(out, "endpoints") || !strings.Contains(out, "version") || !strings.Contains(out, "not installed") {
		t.Errorf("status: code=%d out=%q", code, out)
	}

	code, out, errOut = runCLI(t, "", "rm", listen)
	if code != 0 || !strings.Contains(out, "config valid; agent not installed") {
		t.Errorf("rm: code=%d out=%q err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, "", "rm", listen)
	if code != 1 || !strings.Contains(errOut, "no endpoint listens") {
		t.Errorf("rm missing: code=%d err=%q", code, errOut)
	}
}

func TestCLITestCommand(t *testing.T) {
	p := setupCLIEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	content := fmt.Sprintf("%d https://app.example.com -\n", port)
	if err := os.MkdirAll(filepath.Dir(p.ConfigFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "test")
	if code != 0 || !strings.Contains(out, "200  ok, reached upstream") {
		t.Errorf("test ok: code=%d out=%q err=%q", code, out, errOut)
	}

	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
	}))
	defer forbidden.Close()
	port = forbidden.Listener.Addr().(*net.TCPAddr).Port
	content = fmt.Sprintf("%d https://app.example.com -\n", port)
	if err := os.WriteFile(p.ConfigFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "test")
	if code != 1 || !strings.Contains(out, "403  forbidden") || errOut != "" {
		t.Errorf("test forbidden: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIEdit(t *testing.T) {
	p := setupCLIEnv(t)
	script := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nfor last in \"$@\"; do :; done\necho '# edited by test' >> \"$last\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script+" --wait")
	code, out, errOut := runCLI(t, "", "edit")
	if code != 0 || !strings.Contains(out, "config valid; agent not installed") {
		t.Fatalf("edit: code=%d out=%q err=%q", code, out, errOut)
	}
	data, err := os.ReadFile(p.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# edited by test") {
		t.Errorf("editor did not modify config: %q", data)
	}
}

func TestTokenCommandsWithFakeStore(t *testing.T) {
	p := setupCLIEnv(t)
	if err := os.MkdirAll(filepath.Dir(p.ConfigFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Add(p.ConfigFile, config.AddSpec{Listen: "18443", Upstream: "https://app.example.com", Token: "work"}); err != nil {
		t.Fatal(err)
	}
	mem := token.NewMemory()
	newApp := func(stdin string) (*app, *bytes.Buffer, *bytes.Buffer) {
		var out, errOut bytes.Buffer
		return &app{
			p:       p,
			out:     &out,
			errOut:  &errOut,
			in:      strings.NewReader(stdin),
			storeFn: func(string) (token.Store, error) { return mem, nil },
		}, &out, &errOut
	}

	a, out, errOut := newApp("client-id\nclient-secret\n")
	if err := a.cmdToken([]string{"set", "work"}); err != nil {
		t.Fatalf("token set: %v (stderr %q)", err, errOut.String())
	}
	creds, err := mem.Get("work")
	if err != nil || creds.ClientID != "client-id" || creds.ClientSecret != "client-secret" {
		t.Fatalf("stored creds = %+v, %v", creds, err)
	}
	if !strings.Contains(out.String(), "stored token 'work'") || !strings.Contains(out.String(), "config valid") {
		t.Errorf("token set out = %q", out.String())
	}

	a, out, _ = newApp("")
	if err := a.cmdToken([]string{"list"}); err != nil {
		t.Fatalf("token list: %v", err)
	}
	if strings.TrimSpace(out.String()) != "work  ok" {
		t.Errorf("token list out = %q", out.String())
	}

	a, out, _ = newApp("")
	if err := a.cmdList(nil); err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out.String(), "ok") {
		t.Errorf("list out = %q", out.String())
	}

	a, out, _ = newApp("")
	if err := a.cmdToken([]string{"rm", "work"}); err != nil {
		t.Fatalf("token rm: %v", err)
	}
	if !strings.Contains(out.String(), "removed token 'work'") {
		t.Errorf("token rm out = %q", out.String())
	}
	if _, err := mem.Get("work"); !errors.Is(err, token.ErrNotFound) {
		t.Errorf("token still stored: %v", err)
	}

	a, out, _ = newApp("")
	if err := a.cmdToken([]string{"ls"}); err != nil {
		t.Fatalf("token ls: %v", err)
	}
	if strings.TrimSpace(out.String()) != "work  missing" {
		t.Errorf("token ls out = %q", out.String())
	}

	a, out, _ = newApp("")
	if err := a.cmdList(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "token missing (cfap token set work)") {
		t.Errorf("list missing token out = %q", out.String())
	}

	// Invalid name and empty input are rejected.
	a, _, _ = newApp("")
	if err := a.cmdToken([]string{"set", "bad/name"}); err == nil || !strings.Contains(err.Error(), "invalid token name") {
		t.Errorf("bad token name error = %v", err)
	}
	a, _, _ = newApp("\n")
	if err := a.cmdToken([]string{"set", "other"}); err == nil {
		t.Error("empty client id accepted")
	}
}

func TestTokenListBackendUnavailable(t *testing.T) {
	p := setupCLIEnv(t)
	if err := os.MkdirAll(filepath.Dir(p.ConfigFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Add(p.ConfigFile, config.AddSpec{Listen: "18444", Upstream: "https://app.example.com", Token: "work"}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	a := &app{
		p:       p,
		out:     &out,
		errOut:  &errOut,
		in:      strings.NewReader(""),
		storeFn: func(string) (token.Store, error) { return nil, errors.New("secret-tool not found on PATH") },
	}
	err := a.cmdToken([]string{"list"})
	if err == nil || !strings.Contains(err.Error(), "token store unavailable") {
		t.Errorf("token list error = %v", err)
	}
	if err := a.cmdToken([]string{"set", "work"}); err == nil || !strings.Contains(err.Error(), "token store unavailable") {
		t.Errorf("token set error = %v", err)
	}
	if err := a.cmdList(nil); err != nil {
		t.Fatalf("list should not fail when store unavailable: %v", err)
	}
	if !strings.Contains(out.String(), "token store unavailable") {
		t.Errorf("list output = %q", out.String())
	}
}
