# cfap

Local reverse proxy that maps local ports to HTTP(S) upstreams and can add Cloudflare Access service-token headers, so clients without custom-header support can reach services behind Access.

It is a single Go binary with a built-in proxy. Endpoints live in a plain text file; `cfap` runs the listeners, streams responses without buffering (SSE, websockets, large uploads), and manages a launchd agent on macOS or a systemd user unit on Linux. Tokens are stored in the macOS Keychain or with Linux `secret-tool` (libsecret).

## Quickstart

```bash
brew install nizarcan/tap/cfap
cfap token set work
cfap add 8443 https://app.example.com work
cfap install
cfap test
```

Point clients at `http://127.0.0.1:8443`. On Linux, install `secret-tool` (libsecret) before storing tokens. Prebuilt tarballs for linux/darwin and amd64/arm64 are on the releases page, or build from source with `make install`.

## Commands

| Command | Purpose |
|---|---|
| `cfap list` (`ls`) | Show endpoints and token status |
| `cfap add <listen> <upstream> [token\|-] [flags...]` | Add an endpoint and apply |
| `cfap rm <listen>` | Remove an endpoint and apply |
| `cfap edit` | Open the config in `$EDITOR`, then apply |
| `cfap token set <name>` | Prompt for client id and secret, store, then apply |
| `cfap token rm <name>` | Delete a token, then apply |
| `cfap token list` (`ls`) | Show referenced tokens as ok/missing |
| `cfap install` / `uninstall` | Install or remove the user service |
| `cfap apply` | Validate config and reload the running proxy |
| `cfap status` | Show agent state, paths, endpoint count, version |
| `cfap test` | Request every endpoint and explain the result |
| `cfap logs` | Follow `$STATE/logs/cfap.log` |
| `cfap run` | Run the proxy in the foreground |
| `cfap version` | Print version |

## Configuration

`$CFAP_CONFIG`, default `~/.config/cfap/endpoints.conf`, one endpoint per line:

```text
# listen          upstream                           token  flags
8443              https://app.example.com            work
9000              http://192.0.2.10:3000             -
0.0.0.0:9443      https://198.51.100.5:8443/api      -      insecure
```

| Field | Format |
|---|---|
| listen | `<port>` (binds `127.0.0.1`) or `<addr>:<port>` (IPv4, bracketed IPv6, `localhost`) |
| upstream | `[http[s]://]host[:port][/path]`, scheme defaults to `https`; path prefixes join with the request path |
| token | token name (`^[A-Za-z0-9][A-Za-z0-9_.-]*$`), or `-` for none |
| flags | `insecure`: skip upstream TLS verification |

Malformed short lines, duplicate listens, and unknown flags warn and are skipped; invalid listen, upstream, or token names are fatal. A broken config never replaces the running proxy: reload validates and builds new handlers before swapping listeners.

## Environment

| Variable | Default | Purpose |
|---|---|---|
| `CFAP_CONFIG` | `$XDG_CONFIG_HOME/cfap/endpoints.conf` | Endpoint config |
| `CFAP_STATE_DIR` | `$XDG_STATE_HOME/cfap` | Logs and pid file |
| `CFAP_LABEL` | `local.cfap` | launchd label / systemd unit name |
| `CFAP_KEYCHAIN_PREFIX` | `cf-access-` | Token store service prefix |
| `CFAP_CA_BUNDLE` | system roots | Extra PEM root CA for upstream TLS |
| `EDITOR` | `vi` | Editor used by `cfap edit` |

## Documentation

- [Configuration and proxy behavior](docs/configuration.md)
- [Tokens and service management](docs/service.md)

## Development

```bash
make lint test build
make dist VERSION=v0.1.0
```
