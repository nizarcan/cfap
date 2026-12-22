package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/nizarcan/cfap/internal/config"
	"github.com/nizarcan/cfap/internal/daemon"
	"github.com/nizarcan/cfap/internal/probe"
	"github.com/nizarcan/cfap/internal/proxy"
	"github.com/nizarcan/cfap/internal/service"
	"github.com/nizarcan/cfap/internal/token"
	"golang.org/x/term"
)

func (a *app) openStore() (token.Store, error) {
	fn := a.storeFn
	if fn == nil {
		fn = token.New
	}
	return fn(a.p.KeychainPrefix)
}

func (a *app) ensureConfig() error {
	return config.Ensure(a.p.ConfigFile)
}

func (a *app) loadConfig() (config.Config, error) {
	if err := a.ensureConfig(); err != nil {
		return config.Config{}, err
	}
	cfg, warnings, err := config.Load(a.p.ConfigFile)
	for _, w := range warnings {
		fmt.Fprintf(a.errOut, "cfap: warning: %s\n", w)
	}
	if err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

func (a *app) bufReader() *bufio.Reader {
	if a.reader == nil {
		a.reader = bufio.NewReader(a.in)
	}
	return a.reader
}

func (a *app) readHidden(prompt string) (string, error) {
	fmt.Fprint(a.errOut, prompt)
	if f, ok := a.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(a.errOut)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	line, err := a.bufReader().ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if err != nil && line == "" {
		return "", errors.New("input closed before reading value")
	}
	return strings.TrimSpace(strings.TrimRight(line, "\r\n")), nil
}

func (a *app) validateConfig() error {
	if _, err := a.loadConfig(); err != nil {
		return err
	}
	return proxy.ValidateCABundle(a.p.CABundle)
}

func (a *app) apply() error {
	if err := a.validateConfig(); err != nil {
		return err
	}
	if _, running := daemon.Running(a.p.StateDir); running {
		if _, err := daemon.SignalReload(a.p.StateDir); err != nil {
			return err
		}
		fmt.Fprintln(a.out, "cfap: reloaded")
		return nil
	}
	st, err := service.Status(a.p.Label)
	if err != nil {
		return err
	}
	if st.State != service.StateNotInstalled {
		if err := service.Start(a.p.Label); err != nil {
			return err
		}
		fmt.Fprintln(a.out, "cfap: started")
		return nil
	}
	fmt.Fprintln(a.out, "cfap: config valid; agent not installed (cfap install)")
	return nil
}

func (a *app) cmdVersion(args []string) error {
	fmt.Fprintf(a.out, "cfap %s\n", version)
	return nil
}

func (a *app) cmdList(args []string) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	var store token.Store
	var storeErr error
	needStore := false
	for _, ep := range cfg.Endpoints {
		if ep.Token != "-" {
			needStore = true
			break
		}
	}
	if needStore {
		store, storeErr = a.openStore()
	}
	cache := make(map[string]string)
	fmt.Fprintf(a.out, "%-22s %-42s %-12s %s\n", "LISTEN", "UPSTREAM", "TOKEN", "STATUS")
	for _, ep := range cfg.Endpoints {
		state := "no token"
		if ep.Token != "-" {
			if cached, ok := cache[ep.Token]; ok {
				state = cached
			} else {
				switch {
				case storeErr != nil:
					state = "token store unavailable"
				default:
					if _, err := store.Get(ep.Token); err == nil {
						state = "ok"
					} else if errors.Is(err, token.ErrNotFound) {
						state = fmt.Sprintf("token missing (cfap token set %s)", ep.Token)
					} else {
						state = fmt.Sprintf("token error: %v", err)
					}
				}
				cache[ep.Token] = state
			}
		}
		suffix := ""
		if len(ep.Flags) > 0 {
			suffix = "  [" + strings.Join(ep.Flags, " ") + "]"
		}
		fmt.Fprintf(a.out, "%-22s %-42s %-12s %s%s\n", ep.Listen, ep.Upstream, ep.Token, state, suffix)
	}
	return nil
}

func (a *app) cmdAdd(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: cfap add <listen> <upstream> [token|-] [flags...]")
	}
	listen, upstream := args[0], args[1]
	tokenName := "-"
	if len(args) >= 3 {
		tokenName = args[2]
	}
	flags := args[3:]
	host, port, err := config.ParseListen(listen)
	if err != nil {
		return err
	}
	if _, err := config.ParseUpstream(upstream); err != nil {
		return err
	}
	if tokenName != "-" && !config.ValidTokenName(tokenName) {
		return fmt.Errorf("invalid token name '%s'", tokenName)
	}
	if err := a.ensureConfig(); err != nil {
		return err
	}
	exists, err := config.ListenExists(a.p.ConfigFile, listen)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("an endpoint already listens on %s", listen)
	}
	bindAddr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", bindAddr, err)
	}
	ln.Close()
	if err := config.Add(a.p.ConfigFile, config.AddSpec{
		Listen:   listen,
		Upstream: upstream,
		Token:    tokenName,
		Flags:    flags,
	}); err != nil {
		return err
	}
	if tokenName != "-" {
		if store, err := a.openStore(); err != nil {
			fmt.Fprintf(a.errOut, "cfap: warning: token '%s' not stored yet (cfap token set %s)\n", tokenName, tokenName)
		} else if _, err := store.Get(tokenName); err != nil {
			if errors.Is(err, token.ErrNotFound) {
				fmt.Fprintf(a.errOut, "cfap: warning: token '%s' not stored yet (cfap token set %s)\n", tokenName, tokenName)
			} else {
				fmt.Fprintf(a.errOut, "cfap: warning: token '%s' unavailable: %v\n", tokenName, err)
			}
		}
	}
	return a.apply()
}

func (a *app) cmdRm(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: cfap rm <listen>")
	}
	if err := a.ensureConfig(); err != nil {
		return err
	}
	if err := config.Remove(a.p.ConfigFile, args[0]); err != nil {
		return err
	}
	return a.apply()
}

func (a *app) cmdEdit(args []string) error {
	if err := a.ensureConfig(); err != nil {
		return err
	}
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = "vi"
	}
	parts := strings.Fields(editor)
	cmd := exec.Command(parts[0], append(parts[1:], a.p.ConfigFile)...)
	cmd.Stdin = a.in
	cmd.Stdout = a.out
	cmd.Stderr = a.errOut
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor failed: %w", err)
	}
	return a.apply()
}

func (a *app) cmdToken(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: cfap token set|rm|list [name]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "set":
		if len(rest) != 1 {
			return errors.New("usage: cfap token set <name>")
		}
		name := rest[0]
		if !token.ValidName(name) {
			return fmt.Errorf("invalid token name '%s'", name)
		}
		store, err := a.openStore()
		if err != nil {
			return fmt.Errorf("token store unavailable: %w", err)
		}
		id, err := a.readHidden(fmt.Sprintf("CF-Access-Client-Id for '%s' (hidden): ", name))
		if err != nil {
			return err
		}
		if id == "" {
			return errors.New("client id cannot be empty")
		}
		secret, err := a.readHidden(fmt.Sprintf("CF-Access-Client-Secret for '%s' (hidden): ", name))
		if err != nil {
			return err
		}
		if secret == "" {
			return errors.New("client secret cannot be empty")
		}
		if err := store.Set(name, token.Credentials{ClientID: id, ClientSecret: secret}); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "cfap: stored token '%s'\n", name)
		return a.apply()
	case "rm":
		if len(rest) != 1 {
			return errors.New("usage: cfap token rm <name>")
		}
		name := rest[0]
		if !token.ValidName(name) {
			return fmt.Errorf("invalid token name '%s'", name)
		}
		store, err := a.openStore()
		if err != nil {
			return fmt.Errorf("token store unavailable: %w", err)
		}
		if err := store.Delete(name); err != nil && !errors.Is(err, token.ErrNotFound) {
			return err
		}
		fmt.Fprintf(a.out, "cfap: removed token '%s'\n", name)
		return a.apply()
	case "list", "ls":
		cfg, err := a.loadConfig()
		if err != nil {
			return err
		}
		seen := make(map[string]bool)
		var names []string
		for _, ep := range cfg.Endpoints {
			if ep.Token != "-" && !seen[ep.Token] {
				seen[ep.Token] = true
				names = append(names, ep.Token)
			}
		}
		if len(names) == 0 {
			return nil
		}
		store, err := a.openStore()
		if err != nil {
			return fmt.Errorf("token store unavailable: %w", err)
		}
		for _, name := range names {
			if _, err := store.Get(name); err == nil {
				fmt.Fprintf(a.out, "%s  ok\n", name)
			} else if errors.Is(err, token.ErrNotFound) {
				fmt.Fprintf(a.out, "%s  missing\n", name)
			} else {
				return fmt.Errorf("token '%s': %w", name, err)
			}
		}
		return nil
	default:
		return errors.New("usage: cfap token set|rm|list [name]")
	}
}

func (a *app) serviceOptions() (service.Options, error) {
	exe, err := service.ExecutablePath()
	if err != nil {
		return service.Options{}, err
	}
	return service.Options{
		Label:          a.p.Label,
		Executable:     exe,
		ConfigPath:     a.p.ConfigFile,
		StateDir:       a.p.StateDir,
		KeychainPrefix: a.p.KeychainPrefix,
		CABundle:       a.p.CABundle,
		LogFile:        a.p.LogFile(),
	}, nil
}

func (a *app) cmdInstall(args []string) error {
	if err := a.validateConfig(); err != nil {
		return err
	}
	if err := a.p.EnsureLogFile(); err != nil {
		return err
	}
	opts, err := a.serviceOptions()
	if err != nil {
		return err
	}
	if err := service.Install(opts); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "cfap: installed %s\n", a.p.Label)
	return nil
}

func (a *app) cmdUninstall(args []string) error {
	if err := service.Uninstall(a.p.Label); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "cfap: uninstalled %s (config, state and tokens kept)\n", a.p.Label)
	return nil
}

func (a *app) cmdApply(args []string) error {
	return a.apply()
}

func (a *app) cmdStatus(args []string) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	agent := "not installed"
	if pid, ok := daemon.Running(a.p.StateDir); ok {
		agent = fmt.Sprintf("running (pid %d)", pid)
	} else if st, err := service.Status(a.p.Label); err == nil {
		switch st.State {
		case service.StateRunning:
			if st.PID > 0 {
				agent = fmt.Sprintf("running (pid %d)", st.PID)
			} else {
				agent = "running"
			}
		case service.StateLoaded:
			agent = "loaded, not running"
		default:
			agent = "not installed"
		}
	} else {
		agent = fmt.Sprintf("unavailable (%v)", err)
	}
	fmt.Fprintf(a.out, "%-10s %s\n", "agent", agent)
	fmt.Fprintf(a.out, "%-10s %s\n", "config", a.p.ConfigFile)
	fmt.Fprintf(a.out, "%-10s %s\n", "state", a.p.StateDir)
	fmt.Fprintf(a.out, "%-10s %d\n", "endpoints", len(cfg.Endpoints))
	fmt.Fprintf(a.out, "%-10s %s\n", "version", version)
	return nil
}

func (a *app) cmdTest(args []string) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	results := probe.Check(context.Background(), cfg.Endpoints, probe.Client())
	failed := false
	for _, r := range results {
		if !r.OK {
			failed = true
		}
		fmt.Fprintf(a.out, "%-22s %-42s %s  %s\n", r.Listen, r.Upstream, probe.FormatCode(r.Code), r.Meaning)
	}
	if failed {
		return errSilent
	}
	return nil
}

func (a *app) cmdLogs(args []string) error {
	if err := a.p.EnsureLogFile(); err != nil {
		return err
	}
	tail, err := exec.LookPath("tail")
	if err != nil {
		return errors.New("tail not found on PATH")
	}
	if err := syscall.Exec(tail, []string{"tail", "-n", "50", "-f", a.p.LogFile()}, os.Environ()); err != nil {
		return fmt.Errorf("tail failed: %w", err)
	}
	return nil
}

func (a *app) cmdRun(args []string) error {
	if _, err := a.loadConfig(); err != nil {
		return err
	}
	logger := log.New(a.errOut, "cfap: ", log.LstdFlags)
	opts := daemon.Options{
		ConfigPath:     a.p.ConfigFile,
		StateDir:       a.p.StateDir,
		KeychainPrefix: a.p.KeychainPrefix,
		CABundle:       a.p.CABundle,
		Logger:         logger,
	}
	return daemon.Run(context.Background(), opts)
}
