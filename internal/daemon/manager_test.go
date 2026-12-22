package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/token"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func echoUpstream(name string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s|%s|%s", name, r.Header.Get("CF-Access-Client-Id"), r.URL.Path)
	}))
}

func waitForBody(t *testing.T, url, want string) {
	t.Helper()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = string(data)
			if last == want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("GET %s = %q; want %q", url, last, want)
}

func waitForNoResponse(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s still accepting connections", addr)
}

func TestManagerReloadLifecycle(t *testing.T) {
	upA := echoUpstream("A")
	defer upA.Close()
	upB := echoUpstream("B")
	defer upB.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "endpoints.conf")
	stateDir := filepath.Join(dir, "state")
	store := token.NewMemory()
	if err := store.Set("work", token.Credentials{ClientID: "id", ClientSecret: "secret"}); err != nil {
		t.Fatal(err)
	}

	p1 := freePort(t)
	p2 := freePort(t)
	p3 := freePort(t)
	p4 := freePort(t)
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n", p1, upA.URL))

	var logs bytes.Buffer
	mgr := NewManager(Options{
		ConfigPath:     cfgPath,
		StateDir:       stateDir,
		KeychainPrefix: "cf-access-",
		Logger:         log.New(&logs, "", 0),
		Store:          store,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer mgr.Shutdown()

	url1 := fmt.Sprintf("http://127.0.0.1:%d", p1)
	waitForBody(t, url1+"/foo", "A|id|/foo")

	// Reload with a changed upstream reuses the listener and swaps handlers.
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n", p1, upB.URL))
	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload upstream: %v", err)
	}
	waitForBody(t, url1+"/foo", "B|id|/foo")

	// Adding an endpoint binds a new listener while keeping existing ones.
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n%d %s -\n", p1, upB.URL, p2, upA.URL))
	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload add: %v", err)
	}
	url2 := fmt.Sprintf("http://127.0.0.1:%d", p2)
	waitForBody(t, url2+"/two", "A||/two")
	waitForBody(t, url1+"/foo", "B|id|/foo")

	// Invalid config keeps the old proxy running untouched.
	writeConfigFile(t, cfgPath, "notaport https://app.example.com -\n")
	if err := mgr.Reload(); err == nil {
		t.Fatal("Reload with invalid config succeeded")
	}
	waitForBody(t, url1+"/foo", "B|id|/foo")
	waitForBody(t, url2+"/two", "A||/two")
	if !strings.Contains(logs.String(), "reload failed") {
		t.Errorf("invalid reload not logged: %q", logs.String())
	}

	// A bind failure closes newly opened listeners and keeps the old config.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	blockedPort := blocker.Addr().(*net.TCPAddr).Port
	defer blocker.Close()
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n%d %s -\n%d %s -\n",
		p1, upB.URL, p3, upA.URL, blockedPort, upA.URL))
	if err := mgr.Reload(); err == nil {
		t.Fatal("Reload with occupied port succeeded")
	}
	waitForBody(t, url1+"/foo", "B|id|/foo")
	waitForBody(t, url2+"/two", "A||/two")
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p3), 200*time.Millisecond); err == nil {
		conn.Close()
		t.Error("new listener from failed reload was left open")
	}

	// Removing an endpoint closes its listener.
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n", p1, upB.URL))
	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload remove: %v", err)
	}
	waitForNoResponse(t, fmt.Sprintf("127.0.0.1:%d", p2))
	waitForBody(t, url1+"/foo", "B|id|/foo")

	// A missing token warns and still serves without adding auth headers.
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s work\n%d %s missing\n", p1, upB.URL, p4, upA.URL))
	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload missing token: %v", err)
	}
	if !strings.Contains(logs.String(), `token "missing" not stored`) {
		t.Errorf("missing token warning absent: %q", logs.String())
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/x", p4), nil)
	req.Header.Set("CF-Access-Client-Id", "incoming")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(data) != "A|incoming|/x" {
		t.Errorf("missing-token endpoint body = %q; want headers untouched", data)
	}

	mgr.Shutdown()
	waitForNoResponse(t, fmt.Sprintf("127.0.0.1:%d", p1))
}

func TestManagerStartInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "endpoints.conf")
	writeConfigFile(t, cfgPath, "8443 ftp://bad.example.com -\n")
	mgr := NewManager(Options{
		ConfigPath: cfgPath,
		StateDir:   filepath.Join(dir, "state"),
		Logger:     log.New(io.Discard, "", 0),
		Store:      token.NewMemory(),
	})
	if err := mgr.Start(); err == nil {
		mgr.Shutdown()
		t.Fatal("Start with invalid config succeeded")
	}
	mgr.Shutdown()
}

func TestManagerBuildFailureKeepsOld(t *testing.T) {
	up := echoUpstream("A")
	defer up.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "endpoints.conf")
	port := freePort(t)
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s -\n", port, up.URL))

	var fail bool
	mgr := NewManager(Options{
		ConfigPath: cfgPath,
		StateDir:   filepath.Join(dir, "state"),
		Logger:     log.New(io.Discard, "", 0),
		Store:      token.NewMemory(),
		BuildHandler: func(ep config.Endpoint, creds *token.Credentials, caBundle string, logger *log.Logger) (http.Handler, error) {
			if fail {
				return nil, errors.New("build failed")
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, "ok")
			}), nil
		},
	})
	if err := mgr.Start(); err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitForBody(t, url+"/", "ok")

	fail = true
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s -\n", port, up.URL))
	if err := mgr.Reload(); err == nil {
		t.Fatal("Reload with build failure succeeded")
	}
	waitForBody(t, url+"/", "ok")
}

func TestPIDFile(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := WritePID(stateDir, os.Getpid()); err != nil {
		t.Fatalf("WritePID: %v", err)
	}
	info, err := os.Stat(PIDPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("pid mode = %o; want 600", info.Mode().Perm())
	}
	pid, err := ReadPID(stateDir)
	if err != nil || pid != os.Getpid() {
		t.Fatalf("ReadPID = %d, %v", pid, err)
	}
	if got, ok := Running(stateDir); !ok || got != os.Getpid() {
		t.Errorf("Running = %d, %v", got, ok)
	}
	if !ProcessAlive(os.Getpid()) || ProcessAlive(0) || ProcessAlive(-1) {
		t.Error("ProcessAlive edge cases failed")
	}
	if err := RemovePID(stateDir); err != nil {
		t.Fatal(err)
	}
	if _, ok := Running(stateDir); ok {
		t.Error("Running true after RemovePID")
	}
	if err := WritePID(stateDir, 99999999); err != nil {
		t.Fatal(err)
	}
	if _, ok := Running(stateDir); ok {
		t.Error("Running true for dead pid")
	}
	if _, err := SignalReload(stateDir); err == nil {
		t.Error("SignalReload succeeded for dead pid")
	}
}
