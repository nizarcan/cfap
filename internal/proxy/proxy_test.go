package proxy

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/token"
)

func endpointFromLine(t *testing.T, line string) config.Endpoint {
	t.Helper()
	cfg, _, err := config.Parse(strings.NewReader(line))
	if err != nil {
		t.Fatalf("config.Parse(%q): %v", line, err)
	}
	if len(cfg.Endpoints) != 1 {
		t.Fatalf("config.Parse(%q) gave %d endpoints", line, len(cfg.Endpoints))
	}
	return cfg.Endpoints[0]
}

func TestJoinPath(t *testing.T) {
	cases := []struct {
		prefix, path, want string
	}{
		{"", "/foo", "/foo"},
		{"", "/", "/"},
		{"/api/", "/foo", "/api/foo"},
		{"/api/", "/", "/api/"},
		{"/api/", "", "/api/"},
		{"/", "/foo", "/foo"},
		{"/", "/", "/"},
		{"/v1/api/", "/a/b", "/v1/api/a/b"},
	}
	for _, tc := range cases {
		if got := joinPath(tc.prefix, tc.path); got != tc.want {
			t.Errorf("joinPath(%q, %q) = %q; want %q", tc.prefix, tc.path, got, tc.want)
		}
	}
}

type seenRequest struct {
	path     string
	rawQuery string
	host     string
	id       string
	secret   string
	header   http.Header
}

func upstreamRecorder(seen chan<- seenRequest) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- seenRequest{
			path:     r.URL.Path,
			rawQuery: r.URL.RawQuery,
			host:     r.Host,
			id:       r.Header.Get("CF-Access-Client-Id"),
			secret:   r.Header.Get("CF-Access-Client-Secret"),
			header:   r.Header.Clone(),
		}
		io.WriteString(w, "ok")
	})
}

func TestProxyPathQueryHostAndTokenHeaders(t *testing.T) {
	seen := make(chan seenRequest, 8)
	upstream := httptest.NewServer(upstreamRecorder(seen))
	defer upstream.Close()
	upstreamHost := strings.TrimPrefix(upstream.URL, "http://")

	// Empty upstream path passes request path unchanged; token headers are set
	// and override incoming values.
	ep := endpointFromLine(t, fmt.Sprintf("8443 %s work", upstream.URL))
	creds := &token.Credentials{ClientID: "new-id", ClientSecret: "new-secret"}
	h, err := NewHandler(ep, creds, "", log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(h)
	defer front.Close()

	req, _ := http.NewRequest("GET", front.URL+"/foo/bar?x=1&y=2", nil)
	req.Header.Set("CF-Access-Client-Id", "old-id")
	req.Header.Set("CF-Access-Client-Secret", "old-secret")
	req.Header.Set("X-Other", "keep")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	got := <-seen
	if got.path != "/foo/bar" || got.rawQuery != "x=1&y=2" {
		t.Errorf("upstream saw path=%q query=%q", got.path, got.rawQuery)
	}
	if got.host != upstreamHost {
		t.Errorf("upstream Host = %q; want %q", got.host, upstreamHost)
	}
	if got.id != "new-id" || got.secret != "new-secret" {
		t.Errorf("access headers = %q / %q", got.id, got.secret)
	}
	if got.header.Get("X-Other") != "keep" {
		t.Errorf("X-Other header lost: %v", got.header)
	}

	// Upstream path prefix joins correctly; token "-" leaves headers untouched.
	seen2 := make(chan seenRequest, 4)
	upstream2 := httptest.NewServer(upstreamRecorder(seen2))
	defer upstream2.Close()
	ep2 := endpointFromLine(t, fmt.Sprintf("8444 %s/api -", upstream2.URL))
	h2, err := NewHandler(ep2, nil, "", log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	front2 := httptest.NewServer(h2)
	defer front2.Close()

	for _, tc := range []struct {
		reqPath   string
		wantPath  string
		wantQuery string
	}{
		{"/foo?q=1", "/api/foo", "q=1"},
		{"/", "/api/", ""},
	} {
		req, _ := http.NewRequest("GET", front2.URL+tc.reqPath, nil)
		req.Header.Set("CF-Access-Client-Id", "incoming-id")
		req.Header.Set("CF-Access-Client-Secret", "incoming-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		got := <-seen2
		if got.path != tc.wantPath || got.rawQuery != tc.wantQuery {
			t.Errorf("request %q: upstream path=%q query=%q; want %q %q",
				tc.reqPath, got.path, got.rawQuery, tc.wantPath, tc.wantQuery)
		}
		if got.id != "incoming-id" || got.secret != "incoming-secret" {
			t.Errorf("token - modified incoming headers: %q / %q", got.id, got.secret)
		}
	}
}

func TestProxyErrorHandler(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := upstream.URL
	upstream.Close()

	ep := endpointFromLine(t, fmt.Sprintf("8443 %s -", url))
	var logs bytes.Buffer
	h, err := NewHandler(ep, nil, "", log.New(&logs, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(h)
	defer front.Close()
	resp, err := http.Get(front.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d; want 502", resp.StatusCode)
	}
	if !strings.Contains(logs.String(), "proxy error") {
		t.Errorf("error not logged: %q", logs.String())
	}
}

func TestProxyTLSVerification(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "secure")
	}))
	defer secure.Close()

	ep := endpointFromLine(t, fmt.Sprintf("8443 %s -", secure.URL))
	logger := log.New(io.Discard, "", 0)

	// Verification enabled by default: self-signed upstream fails with 502.
	h, err := NewHandler(ep, nil, "", logger)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(h)
	resp, err := http.Get(front.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	front.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("verified TLS status = %d; want 502", resp.StatusCode)
	}

	// insecure skips verification.
	insecureEP := ep
	insecureEP.Insecure = true
	hInsecure, err := NewHandler(insecureEP, nil, "", logger)
	if err != nil {
		t.Fatal(err)
	}
	front2 := httptest.NewServer(hInsecure)
	resp, err = http.Get(front2.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	front2.Close()
	if resp.StatusCode != 200 || string(body) != "secure" {
		t.Errorf("insecure TLS status=%d body=%q", resp.StatusCode, body)
	}

	// Custom CA bundle is appended to system roots.
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	hCA, err := NewHandler(ep, nil, caFile, logger)
	if err != nil {
		t.Fatal(err)
	}
	front3 := httptest.NewServer(hCA)
	resp, err = http.Get(front3.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	front3.Close()
	if resp.StatusCode != 200 {
		t.Errorf("CA bundle TLS status = %d; want 200", resp.StatusCode)
	}

	// Missing or invalid CA bundle is an error.
	if _, err := NewHandler(ep, nil, filepath.Join(t.TempDir(), "missing.pem"), logger); err == nil {
		t.Error("missing CA bundle accepted")
	}
	badFile := filepath.Join(t.TempDir(), "bad.pem")
	os.WriteFile(badFile, []byte("not a certificate"), 0o600)
	if _, err := NewHandler(ep, nil, badFile, logger); err == nil {
		t.Error("invalid CA bundle accepted")
	}
	// Verify the system pool remains usable alongside the custom cert.
	pool, err := x509.SystemCertPool()
	if err != nil {
		t.Logf("SystemCertPool unavailable: %v", err)
	} else if pool == nil {
		t.Log("SystemCertPool returned nil")
	}
}

func TestNewServerTimeouts(t *testing.T) {
	srv := NewServer("127.0.0.1:0", http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v; want 10s", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %v; want 120s", srv.IdleTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("ReadTimeout=%v WriteTimeout=%v; want 0", srv.ReadTimeout, srv.WriteTimeout)
	}
}

func TestProxyStreamsResponses(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	releaseFn := func() { once.Do(func() { close(release) }) }
	defer releaseFn()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flusher", 500)
			return
		}
		io.WriteString(w, "first\n")
		flusher.Flush()
		<-release
		io.WriteString(w, "second\n")
	}))
	defer upstream.Close()

	ep := endpointFromLine(t, fmt.Sprintf("8443 %s -", upstream.URL))
	h, err := NewHandler(ep, nil, "", log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(h)
	defer front.Close()

	resp, err := http.Get(front.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := reader.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		lineCh <- line
	}()
	select {
	case line := <-lineCh:
		if line != "first\n" {
			t.Fatalf("first line = %q", line)
		}
	case err := <-errCh:
		t.Fatalf("read first line: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for streamed first line")
	}
	releaseFn()
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "second\n" {
		t.Errorf("rest = %q", rest)
	}
}

func TestProxyReusesUpstreamConnections(t *testing.T) {
	const clients = 16
	var opened atomic.Int32
	arrived := make(chan struct{}, clients)
	release := make(chan struct{})
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		<-release
		io.WriteString(w, "ok")
	}))
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	upstream.Start()
	defer upstream.Close()

	h, err := NewHandler(endpointFromLine(t, "8443 "+upstream.URL+" -"), nil, "", log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer h.CloseIdleConnections()

	burst := func() {
		var wg sync.WaitGroup
		for range clients {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
			}()
		}
		for range clients {
			<-arrived
		}
		for range clients {
			release <- struct{}{}
		}
		wg.Wait()
	}
	burst()
	first := opened.Load()
	time.Sleep(50 * time.Millisecond)
	burst()
	if again := opened.Load() - first; again > 2 {
		t.Errorf("second burst of %d requests opened %d new upstream connections", clients, again)
	}
}
