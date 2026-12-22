// Package config parses and edits cfap endpoint configuration.
package config

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Config is the parsed endpoint configuration.
type Config struct {
	Endpoints []Endpoint
}

// Endpoint is one parsed endpoint line.
type Endpoint struct {
	Listen     string
	ListenHost string
	Port       int
	Upstream   string
	Scheme     string
	Host       string
	HostHeader string
	PortString string
	PathPrefix string
	Token      string
	Flags      []string
	Insecure   bool
}

// BindAddr is the host:port passed to net.Listen.
func (e Endpoint) BindAddr() string {
	return net.JoinHostPort(e.ListenHost, strconv.Itoa(e.Port))
}

// ListenKey identifies a listen address for duplicate detection.
func (e Endpoint) ListenKey() string { return e.BindAddr() }

// TargetURL builds the upstream base URL.
func (e Endpoint) TargetURL() *url.URL {
	return &url.URL{
		Scheme: e.Scheme,
		Host:   e.Host + ":" + e.PortString,
		Path:   e.PathPrefix,
	}
}

// Template is the comment header written to a new config file.
const Template = `# cfap endpoints: one per line: <listen> <upstream> [token|-] [flags...]
#   listen    <port> (binds 127.0.0.1) or <addr>:<port>
#   upstream  [http[s]://]host[:port][/path]   (https if no scheme)
#   token     token name (cfap token set <name>), or - for none
#   flags     insecure = skip upstream TLS verification
# Run ` + "`cfap apply`" + ` after editing by hand.
#
# listen  upstream                              token  flags
`

var (
	portOnlyRe  = regexp.MustCompile(`^[0-9]+$`)
	listenRe    = regexp.MustCompile(`^([0-9.]+|\[[0-9A-Fa-f:]+\]|localhost):([0-9]+)$`)
	upstreamRe  = regexp.MustCompile(`^(https?)://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(:([0-9]+))?(/[^\s";{}$\\]*)?$`)
	tokenNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
)

// ValidTokenName reports whether name matches the token name grammar.
func ValidTokenName(name string) bool { return tokenNameRe.MatchString(name) }

// ParseListen parses <port> or <addr>:<port>. A bare port binds 127.0.0.1.
func ParseListen(s string) (host string, port int, err error) {
	if s == "" {
		return "", 0, fmt.Errorf("invalid listen '%s' (use <port> or <addr>:<port>)", s)
	}
	if portOnlyRe.MatchString(s) {
		p, convErr := strconv.Atoi(s)
		if convErr != nil || p < 1 || p > 65535 {
			return "", 0, fmt.Errorf("invalid port in '%s'", s)
		}
		return "127.0.0.1", p, nil
	}
	m := listenRe.FindStringSubmatch(s)
	if m == nil {
		return "", 0, fmt.Errorf("invalid listen '%s' (use <port> or <addr>:<port>)", s)
	}
	hostRaw := m[1]
	p, convErr := strconv.Atoi(m[2])
	if convErr != nil || p < 1 || p > 65535 {
		return "", 0, fmt.Errorf("invalid port in '%s'", s)
	}
	if strings.HasPrefix(hostRaw, "[") {
		inner := hostRaw[1 : len(hostRaw)-1]
		ip := net.ParseIP(inner)
		if ip == nil || !strings.Contains(inner, ":") {
			return "", 0, fmt.Errorf("invalid listen '%s' (use <port> or <addr>:<port>)", s)
		}
		return inner, p, nil
	}
	if hostRaw == "localhost" {
		return "localhost", p, nil
	}
	ip := net.ParseIP(hostRaw)
	if ip == nil || ip.To4() == nil {
		return "", 0, fmt.Errorf("invalid listen '%s' (use <port> or <addr>:<port>)", s)
	}
	return hostRaw, p, nil
}

// ParseUpstream parses [http[s]://]host[:port][/path]. Scheme defaults to https.
func ParseUpstream(s string) (Endpoint, error) {
	normalized := s
	if !strings.Contains(normalized, "://") {
		normalized = "https://" + normalized
	}
	m := upstreamRe.FindStringSubmatch(normalized)
	if m == nil {
		return Endpoint{}, fmt.Errorf("invalid upstream '%s' (use [http[s]://]host[:port][/path])", s)
	}
	scheme := m[1]
	hostRaw := m[2]
	portRaw := m[4]
	path := m[5]
	if strings.HasPrefix(hostRaw, "[") {
		inner := hostRaw[1 : len(hostRaw)-1]
		ip := net.ParseIP(inner)
		if ip == nil || !strings.Contains(inner, ":") {
			return Endpoint{}, fmt.Errorf("invalid upstream '%s' (use [http[s]://]host[:port][/path])", s)
		}
	}
	defaultPort := "443"
	if scheme == "http" {
		defaultPort = "80"
	}
	port := defaultPort
	if portRaw != "" {
		p, convErr := strconv.Atoi(portRaw)
		if convErr != nil || p < 1 || p > 65535 {
			return Endpoint{}, fmt.Errorf("invalid port in upstream '%s'", s)
		}
		port = strconv.Itoa(p)
	}
	if path != "" && !strings.HasSuffix(path, "/") {
		path += "/"
	}
	hostHeader := hostRaw
	if portRaw != "" && portRaw != defaultPort {
		hostHeader = hostRaw + ":" + portRaw
	}
	return Endpoint{
		Upstream:   s,
		Scheme:     scheme,
		Host:       hostRaw,
		HostHeader: hostHeader,
		PortString: port,
		PathPrefix: path,
	}, nil
}

// ParseLine parses one endpoint line. ok is false for blank/comment lines.
func ParseLine(line string) (ep Endpoint, warnings []string, ok bool, err error) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return Endpoint{}, nil, false, nil
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 2 {
		return Endpoint{}, []string{fmt.Sprintf("skipping malformed line: %s", trimmed)}, false, nil
	}
	listenRaw := fields[0]
	upstreamRaw := fields[1]
	host, port, err := ParseListen(listenRaw)
	if err != nil {
		return Endpoint{}, nil, false, err
	}
	ep, err = ParseUpstream(upstreamRaw)
	if err != nil {
		return Endpoint{}, nil, false, err
	}
	ep.Listen = listenRaw
	ep.ListenHost = host
	ep.Port = port
	ep.Upstream = upstreamRaw
	ep.Token = "-"
	if len(fields) >= 3 {
		ep.Token = fields[2]
	}
	if ep.Token != "-" && !ValidTokenName(ep.Token) {
		return Endpoint{}, nil, false, fmt.Errorf("invalid token name '%s'", ep.Token)
	}
	if len(fields) > 3 {
		ep.Flags = append([]string(nil), fields[3:]...)
		for _, flag := range fields[3:] {
			switch flag {
			case "insecure":
				ep.Insecure = true
			default:
				warnings = append(warnings, fmt.Sprintf("unknown flag '%s' on %s, ignored", flag, listenRaw))
			}
		}
	}
	return ep, warnings, true, nil
}

// Parse reads endpoint configuration from r.
func Parse(r io.Reader) (Config, []string, error) {
	var cfg Config
	var warnings []string
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		ep, lineWarnings, ok, err := ParseLine(scanner.Text())
		warnings = append(warnings, lineWarnings...)
		if err != nil {
			return Config{}, warnings, err
		}
		if !ok {
			continue
		}
		key := ep.ListenKey()
		if seen[key] {
			warnings = append(warnings, fmt.Sprintf("%s listed twice, keeping the first", key))
			continue
		}
		seen[key] = true
		cfg.Endpoints = append(cfg.Endpoints, ep)
	}
	if err := scanner.Err(); err != nil {
		return Config{}, warnings, err
	}
	return cfg, warnings, nil
}

// Load parses the config file at path.
func Load(path string) (Config, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, nil, err
	}
	defer f.Close()
	return Parse(f)
}

// Ensure creates the config file with 0600 permissions and the template header.
func Ensure(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(Template); err != nil {
		return err
	}
	return f.Chmod(0o600)
}

// AddSpec describes a new endpoint line.
type AddSpec struct {
	Listen   string
	Upstream string
	Token    string
	Flags    []string
}

// ListenExists reports whether the config already has an endpoint on listen,
// comparing both the raw listen token and the parsed bind address.
func ListenExists(path, listen string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	newHost, newPort, newErr := ParseListen(listen)
	newKey := ""
	if newErr == nil {
		newKey = net.JoinHostPort(newHost, strconv.Itoa(newPort))
	}
	for _, line := range splitLines(string(data)) {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if fields[0] == listen {
			return true, nil
		}
		if newErr == nil {
			if host, port, err := ParseListen(fields[0]); err == nil {
				if net.JoinHostPort(host, strconv.Itoa(port)) == newKey {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// Add validates spec and appends it to the config file.
func Add(path string, spec AddSpec) error {
	if _, _, err := ParseListen(spec.Listen); err != nil {
		return err
	}
	if _, err := ParseUpstream(spec.Upstream); err != nil {
		return err
	}
	if spec.Token == "" {
		spec.Token = "-"
	}
	if spec.Token != "-" && !ValidTokenName(spec.Token) {
		return fmt.Errorf("invalid token name '%s'", spec.Token)
	}
	if err := Ensure(path); err != nil {
		return err
	}
	exists, err := ListenExists(path, spec.Listen)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("an endpoint already listens on %s", spec.Listen)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	flags := strings.Join(spec.Flags, " ")
	line := strings.TrimRight(fmt.Sprintf("%-7s %-40s %-6s %s", spec.Listen, spec.Upstream, spec.Token, flags), " ")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	prefix := ""
	if len(data) > 0 && data[len(data)-1] != '\n' {
		prefix = "\n"
	}
	if _, err := f.WriteString(prefix + line + "\n"); err != nil {
		return err
	}
	return f.Chmod(0o600)
}

// Remove deletes the endpoint listening on listen from the config file.
func Remove(path, listen string) error {
	rawLines, err := readLines(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no endpoint listens on %s", listen)
		}
		return err
	}
	targetHost, targetPort, targetErr := ParseListen(listen)
	targetKey := ""
	if targetErr == nil {
		targetKey = net.JoinHostPort(targetHost, strconv.Itoa(targetPort))
	}
	var out []string
	removed := false
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if !removed && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			fields := strings.Fields(trimmed)
			match := len(fields) > 0 && fields[0] == listen
			if !match && targetErr == nil && len(fields) > 0 {
				if host, port, err := ParseListen(fields[0]); err == nil {
					match = net.JoinHostPort(host, strconv.Itoa(port)) == targetKey
				}
			}
			if match {
				removed = true
				continue
			}
		}
		out = append(out, line)
	}
	if !removed {
		return fmt.Errorf("no endpoint listens on %s", listen)
	}
	return writeLinesAtomic(path, out)
}

// readLines returns lines without trailing newline. A trailing newline yields
// no extra empty element.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return splitLines(string(data)), nil
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(text, "\n")
	return strings.Split(text, "\n")
}

func writeLinesAtomic(path string, lines []string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".endpoints-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
