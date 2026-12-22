// Package daemon runs and reloads the endpoint proxy listeners.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/proxy"
	"github.com/nizarcan/cfap/internal/token"
)

// Options configures a Manager.
type Options struct {
	ConfigPath     string
	StateDir       string
	KeychainPrefix string
	CABundle       string
	Logger         *log.Logger
	Store          token.Store
	BuildHandler   func(ep config.Endpoint, creds *token.Credentials, caBundle string, logger *log.Logger) (http.Handler, error)
}

type handlerBox struct {
	h http.Handler
}

type swapHandler struct {
	v atomic.Value
}

func newSwapHandler(h http.Handler) *swapHandler {
	s := &swapHandler{}
	s.v.Store(&handlerBox{h: h})
	return s
}

func (s *swapHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.v.Load().(*handlerBox).h.ServeHTTP(w, r)
}

func (s *swapHandler) Swap(h http.Handler) {
	s.v.Store(&handlerBox{h: h})
}

type activeEndpoint struct {
	key     string
	ln      net.Listener
	srv     *http.Server
	swap    *swapHandler
	handler http.Handler
	ep      config.Endpoint
}

// Manager owns the active listeners and swaps handlers on reload.
type Manager struct {
	opts   Options
	log    *log.Logger
	mu     sync.Mutex
	active map[string]*activeEndpoint
	closed bool
}

// NewManager builds a Manager with defaults applied.
func NewManager(opts Options) *Manager {
	if opts.Logger == nil {
		opts.Logger = log.Default()
	}
	if opts.BuildHandler == nil {
		opts.BuildHandler = func(ep config.Endpoint, creds *token.Credentials, caBundle string, logger *log.Logger) (http.Handler, error) {
			return proxy.NewHandler(ep, creds, caBundle, logger)
		}
	}
	return &Manager{
		opts:   opts,
		log:    opts.Logger,
		active: make(map[string]*activeEndpoint),
	}
}

type builtEndpoint struct {
	key     string
	ep      config.Endpoint
	handler http.Handler
}

func (m *Manager) buildConfig() ([]builtEndpoint, error) {
	cfg, warnings, err := config.Load(m.opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	for _, w := range warnings {
		m.log.Printf("warning: %s", w)
	}
	if err := proxy.ValidateCABundle(m.opts.CABundle); err != nil {
		return nil, err
	}
	store := m.opts.Store
	var storeErr error
	if store == nil {
		store, storeErr = token.New(m.opts.KeychainPrefix)
	}
	credsByName := make(map[string]*token.Credentials)
	missing := make(map[string]bool)
	backendWarned := false
	built := make([]builtEndpoint, 0, len(cfg.Endpoints))
	for _, ep := range cfg.Endpoints {
		var creds *token.Credentials
		if ep.Token != "-" {
			if c, ok := credsByName[ep.Token]; ok {
				creds = c
			} else if !missing[ep.Token] {
				if storeErr != nil {
					missing[ep.Token] = true
					if !backendWarned {
						m.log.Printf("warning: token store unavailable: %v", storeErr)
						backendWarned = true
					}
					m.log.Printf("warning: token %q unavailable, serving %s without auth headers", ep.Token, ep.Listen)
				} else {
					c, err := store.Get(ep.Token)
					if err == nil {
						cc := c
						credsByName[ep.Token] = &cc
						creds = &cc
					} else if errors.Is(err, token.ErrNotFound) {
						missing[ep.Token] = true
						m.log.Printf("warning: token %q not stored (cfap token set %s), serving %s without auth headers", ep.Token, ep.Token, ep.Listen)
					} else {
						missing[ep.Token] = true
						m.log.Printf("warning: token %q unavailable: %v, serving %s without auth headers", ep.Token, err, ep.Listen)
					}
				}
			}
		}
		h, err := m.opts.BuildHandler(ep, creds, m.opts.CABundle, m.log)
		if err != nil {
			return nil, fmt.Errorf("endpoint %s: %w", ep.Listen, err)
		}
		built = append(built, builtEndpoint{key: ep.BindAddr(), ep: ep, handler: h})
	}
	return built, nil
}

// Start loads the config, binds listeners, and starts serving.
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("manager is closed")
	}
	if len(m.active) > 0 {
		return errors.New("manager already started")
	}
	built, err := m.buildConfig()
	if err != nil {
		return err
	}
	return m.commit(built)
}

// Reload validates and builds the new config before touching listeners. On
// failure the previous configuration keeps serving.
func (m *Manager) Reload() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("manager is closed")
	}
	built, err := m.buildConfig()
	if err != nil {
		m.log.Printf("reload failed: %v", err)
		return err
	}
	if err := m.commit(built); err != nil {
		m.log.Printf("reload failed: %v", err)
		return err
	}
	return nil
}

func (m *Manager) commit(built []builtEndpoint) error {
	newByKey := make(map[string]builtEndpoint, len(built))
	for _, b := range built {
		newByKey[b.key] = b
	}
	type pendingNew struct {
		b  builtEndpoint
		ln net.Listener
	}
	var newOnes []pendingNew
	for _, b := range built {
		if _, exists := m.active[b.key]; exists {
			continue
		}
		ln, err := net.Listen("tcp", b.key)
		if err != nil {
			for _, p := range newOnes {
				p.ln.Close()
			}
			return fmt.Errorf("listen %s: %w", b.key, err)
		}
		newOnes = append(newOnes, pendingNew{b: b, ln: ln})
	}

	for key, a := range m.active {
		if b, ok := newByKey[key]; ok {
			old := a.handler
			a.handler = b.handler
			a.ep = b.ep
			a.swap.Swap(b.handler)
			if closer, ok := old.(interface{ CloseIdleConnections() }); ok {
				closer.CloseIdleConnections()
			}
		}
	}

	var removed []*activeEndpoint
	for key, a := range m.active {
		if _, ok := newByKey[key]; !ok {
			removed = append(removed, a)
			delete(m.active, key)
		}
	}

	for _, p := range newOnes {
		swap := newSwapHandler(p.b.handler)
		srv := proxy.NewServer(p.b.key, swap)
		a := &activeEndpoint{
			key:     p.b.key,
			ln:      p.ln,
			srv:     srv,
			swap:    swap,
			handler: p.b.handler,
			ep:      p.b.ep,
		}
		m.active[p.b.key] = a
		go m.serve(srv, p.ln)
	}

	for _, a := range removed {
		if closer, ok := a.handler.(interface{ CloseIdleConnections() }); ok {
			closer.CloseIdleConnections()
		}
		a.ln.Close()
		go shutdownServer(a.srv, 5*time.Second)
	}
	return nil
}

func (m *Manager) serve(srv *http.Server, ln net.Listener) {
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		m.log.Printf("server %s stopped: %v", ln.Addr(), err)
	}
}

func shutdownServer(srv *http.Server, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
}

// Shutdown gracefully stops all listeners with a bounded timeout.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	active := make([]*activeEndpoint, 0, len(m.active))
	for key, a := range m.active {
		active = append(active, a)
		delete(m.active, key)
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, a := range active {
		wg.Add(1)
		go func(a *activeEndpoint) {
			defer wg.Done()
			if closer, ok := a.handler.(interface{ CloseIdleConnections() }); ok {
				closer.CloseIdleConnections()
			}
			shutdownServer(a.srv, 5*time.Second)
		}(a)
	}
	wg.Wait()
}
