package daemon

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/nizarcan/cfap/internal/paths"
)

// Run starts the daemon, writes the pid file, reloads on SIGHUP, and shuts
// down gracefully on SIGINT/SIGTERM or context cancellation.
func Run(ctx context.Context, opts Options) error {
	if opts.Logger == nil {
		opts.Logger = log.New(os.Stderr, "cfap: ", log.LstdFlags)
	}
	p := paths.Paths{StateDir: opts.StateDir}
	if err := p.EnsureLogFile(); err != nil {
		return err
	}
	m := NewManager(opts)
	if err := m.Start(); err != nil {
		return err
	}
	if err := WritePID(opts.StateDir, os.Getpid()); err != nil {
		m.Shutdown()
		return err
	}
	defer RemovePID(opts.StateDir)

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	for {
		select {
		case <-ctx.Done():
			m.Shutdown()
			return nil
		case sig := <-sigCh:
			switch sig {
			case syscall.SIGHUP:
				m.log.Printf("reloading %s", opts.ConfigPath)
				if err := m.Reload(); err == nil {
					m.log.Printf("reloaded")
				}
			default:
				m.log.Printf("shutting down")
				m.Shutdown()
				return nil
			}
		}
	}
}
