// Command cfap is a local reverse proxy that can add Cloudflare Access
// service-token headers to upstream requests.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nizarcan/cfap/internal/paths"
	"github.com/nizarcan/cfap/internal/token"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: cfap <command>

endpoints
  list                              show endpoints and token status
  add <listen> <upstream> [token] [flags...]
                                    add an endpoint and apply
  rm <listen>                       remove an endpoint and apply
  edit                              open endpoints.conf in $EDITOR, then apply

tokens (Cloudflare Access service tokens)
  token set <name>                  store/replace a token (prompts), then apply
  token rm <name>                   delete a token, then apply
  token list                        tokens referenced by endpoints

service
  install                           install and start the user service
  uninstall                         stop and remove the user service
  apply                             validate config and reload the running proxy
  status                            service state, paths, endpoint count, version
  test                              request every endpoint and explain the result
  logs                              follow the proxy log
  run                               run the proxy in the foreground

endpoint fields
  listen    <port> (binds 127.0.0.1) or <addr>:<port>
  upstream  [http[s]://]host[:port][/path]   (scheme defaults to https)
  token     token name, or "-" for none
  flags     insecure  (skip upstream TLS verification)

examples
  cfap token set work
  cfap add 8443 https://app.example.com work
  cfap add 9000 http://192.0.2.10:3000 -
  cfap add 0.0.0.0:9443 https://198.51.100.5:8443/api - insecure

version
  cfap version                      print version
`

var errSilent = errors.New("silent failure")

type app struct {
	p       paths.Paths
	out     io.Writer
	errOut  io.Writer
	in      io.Reader
	reader  *bufio.Reader
	storeFn func(prefix string) (token.Store, error)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}

func run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	a := &app{
		p:       paths.Resolve(),
		out:     stdout,
		errOut:  stderr,
		in:      stdin,
		storeFn: token.New,
	}
	if len(args) == 0 {
		fmt.Fprint(a.out, usage)
		return 0
	}
	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(a.out, usage)
		return 0
	case "version":
		err = a.cmdVersion(rest)
	case "list", "ls":
		err = a.cmdList(rest)
	case "add":
		err = a.cmdAdd(rest)
	case "rm":
		err = a.cmdRm(rest)
	case "edit":
		err = a.cmdEdit(rest)
	case "token":
		err = a.cmdToken(rest)
	case "install":
		err = a.cmdInstall(rest)
	case "uninstall":
		err = a.cmdUninstall(rest)
	case "apply":
		err = a.cmdApply(rest)
	case "status":
		err = a.cmdStatus(rest)
	case "test":
		err = a.cmdTest(rest)
	case "logs":
		err = a.cmdLogs(rest)
	case "run":
		err = a.cmdRun(rest)
	default:
		fmt.Fprint(a.errOut, usage)
		return 1
	}
	if err != nil {
		if errors.Is(err, errSilent) {
			return 1
		}
		fmt.Fprintf(a.errOut, "cfap: %v\n", err)
		return 1
	}
	return 0
}

func (a *app) printUsage() {
	fmt.Fprint(a.out, usage)
}
