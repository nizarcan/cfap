//go:build linux

package token

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFakeSecretTool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
dir="$FAKE_SECRET_DIR"
cmd=$1
shift
case "$cmd" in
  lookup)
    svc=$2
    acct=$4
    f="$dir/$svc.$acct"
    if [ -f "$f" ]; then
      cat "$f"
    else
      exit 1
    fi
    ;;
  store)
    svc=$3
    acct=$5
    cat > "$dir/$svc.$acct"
    ;;
  clear)
    svc=$2
    acct=$4
    rm -f "$dir/$svc.$acct"
    ;;
  *)
    echo "unexpected command $cmd" >&2
    exit 2
    ;;
esac
`
	path := filepath.Join(dir, "secret-tool")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLinuxStoreCommands(t *testing.T) {
	binDir := writeFakeSecretTool(t)
	dataDir := t.TempDir()
	t.Setenv("FAKE_SECRET_DIR", dataDir)
	t.Setenv("PATH", binDir+":/usr/bin:/bin")
	store, err := New("cf-access-")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := store.Get("work"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing = %v; want ErrNotFound", err)
	}
	want := Credentials{ClientID: "client-id-value", ClientSecret: "client-secret-value"}
	if err := store.Set("work", want); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get("work")
	if err != nil || got != want {
		t.Fatalf("Get = %+v, %v; want %+v", got, err, want)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "cf-access-work.client-id")); err != nil {
		t.Errorf("client-id item missing: %v", err)
	}
	if err := store.Delete("work"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get("work"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v; want ErrNotFound", err)
	}
}

func TestLinuxStoreLookupFailure(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'Failed to connect to bus' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "secret-tool"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	store, err := New("cf-access-")
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Get("work")
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Get failure = %v; want clear error", err)
	}
	if !contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("error missing stderr detail: %v", err)
	}
}

func TestLinuxStoreMissingBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := New("cf-access-"); err == nil {
		t.Fatal("New succeeded without secret-tool")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
