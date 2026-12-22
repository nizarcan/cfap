package daemon

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nizarcan/cfap/internal/token"
)

func TestRunLifecycle(t *testing.T) {
	up := echoUpstream("A")
	defer up.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "endpoints.conf")
	stateDir := filepath.Join(dir, "state")
	port := freePort(t)
	writeConfigFile(t, cfgPath, fmt.Sprintf("%d %s -\n", port, up.URL))

	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			ConfigPath:     cfgPath,
			StateDir:       stateDir,
			KeychainPrefix: "cf-access-",
			Logger:         log.New(&logs, "", 0),
			Store:          token.NewMemory(),
		})
	}()

	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitForBody(t, url+"/", "A||/")

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(PIDPath(stateDir)); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pid file was not written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid, ok := Running(stateDir); !ok || pid != os.Getpid() {
		t.Errorf("Running = %d, %v; want current pid %d", pid, ok, os.Getpid())
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
	if _, err := os.Stat(PIDPath(stateDir)); !os.IsNotExist(err) {
		t.Errorf("pid file still exists after shutdown: %v", err)
	}
	waitForNoResponse(t, fmt.Sprintf("127.0.0.1:%d", port))

	// Logs dir/file exist with private permissions.
	info, err := os.Stat(filepath.Join(stateDir, "logs", "cfap.log"))
	if err != nil {
		t.Fatalf("log file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("log file mode = %o; want 600", info.Mode().Perm())
	}
	_ = io.Discard
}
