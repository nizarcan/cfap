// Package service installs and controls the per-user background service.
package service

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Options configures a generated service definition.
type Options struct {
	Label          string
	Executable     string
	ConfigPath     string
	StateDir       string
	KeychainPrefix string
	CABundle       string
	LogFile        string
}

// State is the observed service state.
type State string

const (
	StateNotInstalled State = "not installed"
	StateLoaded       State = "loaded"
	StateRunning      State = "running"
)

// AgentStatus describes the service state and optional process id.
type AgentStatus struct {
	State State
	PID   int
}

// ErrUnsupported reports that service management is unavailable.
var ErrUnsupported = errors.New("service management is not supported on this platform")

var labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// ValidLabel reports whether label is safe for service names and filenames.
func ValidLabel(label string) bool { return labelRe.MatchString(label) }

// ExecutablePath resolves a stable path to the running binary without
// resolving symlinks, so package-manager bin symlinks stay intact.
func ExecutablePath() (string, error) {
	return resolveExecutable(os.Args[0], exec.LookPath)
}

func resolveExecutable(arg0 string, lookPath func(string) (string, error)) (string, error) {
	if arg0 == "" {
		return "", errors.New("cannot determine executable path")
	}
	if strings.ContainsRune(arg0, os.PathSeparator) || strings.Contains(arg0, "/") {
		abs, err := filepath.Abs(arg0)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	p, err := lookPath(arg0)
	if err != nil {
		return "", fmt.Errorf("resolve executable %q: %w", arg0, err)
	}
	if !filepath.IsAbs(p) {
		p, err = filepath.Abs(p)
		if err != nil {
			return "", err
		}
	}
	return p, nil
}

func normalizeOptions(opts Options) (Options, error) {
	if !ValidLabel(opts.Label) {
		return opts, fmt.Errorf("invalid service label %q", opts.Label)
	}
	if opts.Executable == "" {
		return opts, errors.New("executable path is required")
	}
	if opts.LogFile == "" && opts.StateDir != "" {
		opts.LogFile = filepath.Join(opts.StateDir, "logs", "cfap.log")
	}
	return opts, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// RenderPlist renders the macOS LaunchAgent property list.
func RenderPlist(opts Options) (string, error) {
	opts, err := normalizeOptions(opts)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	fmt.Fprintf(&b, "<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	fmt.Fprintf(&b, "<plist version=\"1.0\">\n")
	fmt.Fprintf(&b, "<dict>\n")
	fmt.Fprintf(&b, "    <key>Label</key><string>%s</string>\n", xmlEscape(opts.Label))
	fmt.Fprintf(&b, "    <key>ProgramArguments</key>\n")
	fmt.Fprintf(&b, "    <array>\n")
	fmt.Fprintf(&b, "        <string>%s</string>\n", xmlEscape(opts.Executable))
	fmt.Fprintf(&b, "        <string>run</string>\n")
	fmt.Fprintf(&b, "    </array>\n")
	fmt.Fprintf(&b, "    <key>EnvironmentVariables</key>\n")
	fmt.Fprintf(&b, "    <dict>\n")
	fmt.Fprintf(&b, "        <key>PATH</key><string>/usr/bin:/bin:/usr/sbin:/sbin</string>\n")
	fmt.Fprintf(&b, "        <key>CFAP_CONFIG</key><string>%s</string>\n", xmlEscape(opts.ConfigPath))
	fmt.Fprintf(&b, "        <key>CFAP_STATE_DIR</key><string>%s</string>\n", xmlEscape(opts.StateDir))
	fmt.Fprintf(&b, "        <key>CFAP_KEYCHAIN_PREFIX</key><string>%s</string>\n", xmlEscape(opts.KeychainPrefix))
	if opts.CABundle != "" {
		fmt.Fprintf(&b, "        <key>CFAP_CA_BUNDLE</key><string>%s</string>\n", xmlEscape(opts.CABundle))
	}
	fmt.Fprintf(&b, "        <key>CFAP_LABEL</key><string>%s</string>\n", xmlEscape(opts.Label))
	fmt.Fprintf(&b, "    </dict>\n")
	fmt.Fprintf(&b, "    <key>RunAtLoad</key><true/>\n")
	fmt.Fprintf(&b, "    <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>\n")
	fmt.Fprintf(&b, "    <key>ThrottleInterval</key><integer>30</integer>\n")
	fmt.Fprintf(&b, "    <key>ProcessType</key><string>Background</string>\n")
	fmt.Fprintf(&b, "    <key>StandardOutPath</key><string>%s</string>\n", xmlEscape(opts.LogFile))
	fmt.Fprintf(&b, "    <key>StandardErrorPath</key><string>%s</string>\n", xmlEscape(opts.LogFile))
	fmt.Fprintf(&b, "</dict>\n")
	fmt.Fprintf(&b, "</plist>\n")
	return b.String(), nil
}

func systemdEscapeValue(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	return r.Replace(s)
}

func systemdExecArg(s string) string {
	if s == "" {
		return `""`
	}
	escaped := strings.ReplaceAll(systemdEscapeValue(s), "$", "$$")
	if strings.ContainsAny(s, " \t\n\"'\\") {
		return `"` + escaped + `"`
	}
	return escaped
}

// RenderSystemdUnit renders the systemd user unit.
func RenderSystemdUnit(opts Options) (string, error) {
	opts, err := normalizeOptions(opts)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Unit]\n")
	fmt.Fprintf(&b, "Description=cfap local reverse proxy\n")
	fmt.Fprintf(&b, "\n")
	fmt.Fprintf(&b, "[Service]\n")
	fmt.Fprintf(&b, "Type=simple\n")
	fmt.Fprintf(&b, "ExecStart=%s run\n", systemdExecArg(opts.Executable))
	fmt.Fprintf(&b, "ExecReload=/bin/kill -HUP $MAINPID\n")
	fmt.Fprintf(&b, "Restart=on-failure\n")
	fmt.Fprintf(&b, "RestartSec=30\n")
	fmt.Fprintf(&b, "NoNewPrivileges=yes\n")
	fmt.Fprintf(&b, "PrivateTmp=yes\n")
	fmt.Fprintf(&b, "UMask=0077\n")
	fmt.Fprintf(&b, "Environment=\"CFAP_CONFIG=%s\"\n", systemdEscapeValue(opts.ConfigPath))
	fmt.Fprintf(&b, "Environment=\"CFAP_STATE_DIR=%s\"\n", systemdEscapeValue(opts.StateDir))
	fmt.Fprintf(&b, "Environment=\"CFAP_KEYCHAIN_PREFIX=%s\"\n", systemdEscapeValue(opts.KeychainPrefix))
	if opts.CABundle != "" {
		fmt.Fprintf(&b, "Environment=\"CFAP_CA_BUNDLE=%s\"\n", systemdEscapeValue(opts.CABundle))
	}
	fmt.Fprintf(&b, "Environment=\"CFAP_LABEL=%s\"\n", systemdEscapeValue(opts.Label))
	fmt.Fprintf(&b, "StandardOutput=append:%s\n", strings.ReplaceAll(opts.LogFile, "%", "%%"))
	fmt.Fprintf(&b, "StandardError=append:%s\n", strings.ReplaceAll(opts.LogFile, "%", "%%"))
	fmt.Fprintf(&b, "\n")
	fmt.Fprintf(&b, "[Install]\n")
	fmt.Fprintf(&b, "WantedBy=default.target\n")
	return b.String(), nil
}
