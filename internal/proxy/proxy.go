// Package proxy builds the HTTP reverse proxy handlers and servers.
package proxy

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"time"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/token"
)

// maxIdleUpstreamConns replaces Go's default of 2 per host. With more clients
// than that, nearly every HTTP/1.1 request would open a new connection, which
// under load runs the machine out of ephemeral ports.
const maxIdleUpstreamConns = 64

// Handler wraps a ReverseProxy and its transport.
type Handler struct {
	proxy     *httputil.ReverseProxy
	transport *http.Transport
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.proxy.ServeHTTP(w, r)
}

// CloseIdleConnections releases idle upstream connections.
func (h *Handler) CloseIdleConnections() {
	if h.transport != nil {
		h.transport.CloseIdleConnections()
	}
}

// NewHandler builds a reverse proxy for one endpoint. creds may be nil, in
// which case no Access headers are added and incoming headers are left alone.
func NewHandler(ep config.Endpoint, creds *token.Credentials, caBundle string, errLog *log.Logger) (*Handler, error) {
	transport, err := newTransport(ep.Insecure, caBundle)
	if err != nil {
		return nil, err
	}
	if errLog == nil {
		errLog = log.Default()
	}
	target := ep.TargetURL()
	prefix := target.Path
	prefixEscaped := target.EscapedPath()

	director := func(req *http.Request) {
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		if prefix != "" {
			req.URL.Path = joinPath(prefix, req.URL.Path)
			if req.URL.RawPath != "" {
				req.URL.RawPath = joinPath(prefixEscaped, req.URL.RawPath)
			}
		}
		req.Host = ep.HostHeader
		if creds != nil {
			req.Header.Set("CF-Access-Client-Id", creds.ClientID)
			req.Header.Set("CF-Access-Client-Secret", creds.ClientSecret)
		}
	}

	rp := &httputil.ReverseProxy{
		Director:      director,
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			errLog.Printf("proxy error for %s: %v", ep.Listen, err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	return &Handler{proxy: rp, transport: transport}, nil
}

// NewServer returns an http.Server with streaming-friendly timeouts.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

func joinPath(prefix, path string) string {
	if prefix == "" {
		return path
	}
	if path == "" {
		path = "/"
	}
	return strings.TrimSuffix(prefix, "/") + "/" + strings.TrimPrefix(path, "/")
}

func loadCABundle(path string) (*x509.CertPool, error) {
	pemData, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read CA bundle %s: %w", path, err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, fmt.Errorf("no certificates found in CA bundle %s", path)
	}
	return pool, nil
}

// ValidateCABundle checks that caBundle, when set, is readable and contains
// at least one certificate.
func ValidateCABundle(caBundle string) error {
	if caBundle == "" {
		return nil
	}
	_, err := loadCABundle(caBundle)
	return err
}

func newTransport(insecure bool, caBundle string) (*http.Transport, error) {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConnsPerHost = maxIdleUpstreamConns

	tlsConfig := transport.TLSClientConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	} else {
		tlsConfig = tlsConfig.Clone()
	}
	tlsConfig.InsecureSkipVerify = insecure
	if caBundle != "" {
		pool, err := loadCABundle(caBundle)
		if err != nil {
			return nil, err
		}
		tlsConfig.RootCAs = pool
	}
	transport.TLSClientConfig = tlsConfig
	return transport, nil
}
