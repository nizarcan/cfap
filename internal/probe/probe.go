// Package probe requests each endpoint and classifies the response.
package probe

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nizarcan/cfap/internal/config"
)

// Result is the outcome for one endpoint.
type Result struct {
	Listen   string
	Upstream string
	Code     int
	Meaning  string
	OK       bool
}

// Client returns the HTTP client used by `cfap test`.
func Client() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// URLFor returns the local probe URL for an endpoint.
func URLFor(ep config.Endpoint) string {
	host := ep.ListenHost
	if host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" || host == "[::]" {
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(ep.Port)) + "/"
}

// Classify maps a status code and redirect Location to a meaning and pass flag.
func Classify(code int, location string) (meaning string, ok bool) {
	switch {
	case code == 0:
		return "no response (proxy down or upstream unreachable)", false
	case code == 301 || code == 302 || code == 307 || code == 308:
		if strings.Contains(location, "cloudflareaccess.com") {
			return "Cloudflare Access login redirect (token missing or rejected)", false
		}
		return "ok, upstream redirects", true
	case code == 403:
		return "forbidden", false
	case code >= 500 && code <= 599:
		return "upstream error", false
	default:
		return "ok, reached upstream", true
	}
}

// Check probes every endpoint sequentially and returns results.
func Check(ctx context.Context, endpoints []config.Endpoint, client *http.Client) []Result {
	if client == nil {
		client = Client()
	}
	results := make([]Result, 0, len(endpoints))
	for _, ep := range endpoints {
		res := Result{Listen: ep.Listen, Upstream: ep.Upstream}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, URLFor(ep), nil)
		if err != nil {
			meaning, ok := Classify(0, "")
			res.Meaning, res.OK = meaning, ok
			results = append(results, res)
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			meaning, ok := Classify(0, "")
			res.Meaning, res.OK = meaning, ok
			results = append(results, res)
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		res.Code = resp.StatusCode
		res.Meaning, res.OK = Classify(resp.StatusCode, resp.Header.Get("Location"))
		results = append(results, res)
	}
	return results
}

// FormatCode renders a status code as three digits, using 000 for no response.
func FormatCode(code int) string {
	if code == 0 {
		return "000"
	}
	return fmt.Sprintf("%03d", code)
}
