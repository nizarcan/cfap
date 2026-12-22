package probe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/nizarcan/cfap/internal/config"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		code     int
		location string
		ok       bool
		contains string
	}{
		{0, "", false, "no response"},
		{301, "https://team.cloudflareaccess.com/cdn-cgi/access/login", false, "Cloudflare Access login redirect"},
		{302, "https://team.cloudflareaccess.com/x", false, "Cloudflare Access login redirect"},
		{307, "https://team.cloudflareaccess.com/x", false, "Cloudflare Access login redirect"},
		{308, "https://team.cloudflareaccess.com/x", false, "Cloudflare Access login redirect"},
		{302, "https://example.com/elsewhere", true, "upstream redirects"},
		{301, "", true, "upstream redirects"},
		{403, "", false, "forbidden"},
		{500, "", false, "upstream error"},
		{502, "", false, "upstream error"},
		{503, "", false, "upstream error"},
		{200, "", true, "reached upstream"},
		{401, "", true, "reached upstream"},
		{404, "", true, "reached upstream"},
	}
	for _, tc := range cases {
		meaning, ok := Classify(tc.code, tc.location)
		if ok != tc.ok || !strings.Contains(meaning, tc.contains) {
			t.Errorf("Classify(%d, %q) = %q, %v; want ok=%v containing %q",
				tc.code, tc.location, meaning, ok, tc.ok, tc.contains)
		}
	}
}

func TestURLFor(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"8443 https://app.example.com -", "http://127.0.0.1:8443/"},
		{"0.0.0.0:9443 https://app.example.com -", "http://127.0.0.1:9443/"},
		{"[::]:9444 https://app.example.com -", "http://[::1]:9444/"},
		{"[::1]:9445 https://app.example.com -", "http://[::1]:9445/"},
		{"localhost:8080 https://app.example.com -", "http://localhost:8080/"},
		{"127.0.0.1:9000 https://app.example.com -", "http://127.0.0.1:9000/"},
	}
	for _, tc := range cases {
		cfg, _, err := config.Parse(strings.NewReader(tc.line + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := URLFor(cfg.Endpoints[0]); got != tc.want {
			t.Errorf("URLFor(%q) = %q; want %q", tc.line, got, tc.want)
		}
	}
}

func endpointForServer(t *testing.T, serverURL string) config.Endpoint {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return config.Endpoint{
		Listen:     strconv.Itoa(port),
		ListenHost: "127.0.0.1",
		Port:       port,
		Upstream:   "https://app.example.com",
	}
}

func TestCheck(t *testing.T) {
	makeServer := func(code int, location string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if location != "" {
				w.Header().Set("Location", location)
			}
			w.WriteHeader(code)
			io.WriteString(w, "body")
		}))
	}
	okSrv := makeServer(200, "")
	defer okSrv.Close()
	forbiddenSrv := makeServer(403, "")
	defer forbiddenSrv.Close()
	cfSrv := makeServer(302, "https://team.cloudflareaccess.com/cdn-cgi/access/login")
	defer cfSrv.Close()
	otherRedirectSrv := makeServer(301, "https://example.com/other")
	defer otherRedirectSrv.Close()
	errSrv := makeServer(502, "")
	defer errSrv.Close()

	endpoints := []config.Endpoint{
		endpointForServer(t, okSrv.URL),
		endpointForServer(t, forbiddenSrv.URL),
		endpointForServer(t, cfSrv.URL),
		endpointForServer(t, otherRedirectSrv.URL),
		endpointForServer(t, errSrv.URL),
	}
	results := Check(context.Background(), endpoints, Client())
	if len(results) != len(endpoints) {
		t.Fatalf("got %d results", len(results))
	}
	wantOK := []bool{true, false, false, true, false}
	wantCode := []int{200, 403, 302, 301, 502}
	wantMeaning := []string{"reached upstream", "forbidden", "Cloudflare Access login redirect", "upstream redirects", "upstream error"}
	for i, r := range results {
		if r.OK != wantOK[i] || r.Code != wantCode[i] || !strings.Contains(r.Meaning, wantMeaning[i]) {
			t.Errorf("result %d = %+v; want ok=%v code=%d meaning~%q",
				i, r, wantOK[i], wantCode[i], wantMeaning[i])
		}
	}

	// No listener gives code 0 / no response.
	dead := config.Endpoint{Listen: "1", ListenHost: "127.0.0.1", Port: 1, Upstream: "https://app.example.com"}
	res := Check(context.Background(), []config.Endpoint{dead}, Client())
	if len(res) != 1 || res[0].OK || res[0].Code != 0 || FormatCode(res[0].Code) != "000" {
		t.Errorf("dead result = %+v", res)
	}
}

func TestFormatCode(t *testing.T) {
	if FormatCode(0) != "000" || FormatCode(200) != "200" || FormatCode(7) != "007" {
		t.Error("FormatCode mismatch")
	}
}
