# Configuration and proxy behavior

## Endpoint file

`$CFAP_CONFIG` defaults to `$XDG_CONFIG_HOME/cfap/endpoints.conf` (or `~/.config/cfap/endpoints.conf`). New files are created with mode `0600` and a comment header. Blank lines and lines starting with `#` are ignored.

Each endpoint line has two or more fields:

```text
<listen> <upstream> [token|-] [flags...]
```

- `listen`: a bare port binds `127.0.0.1`; otherwise `<addr>:<port>` with an IPv4 address, bracketed IPv6 address, or `localhost`.
- `upstream`: `[http[s]://]host[:port][/path]`; the scheme defaults to `https`. A non-empty path is normalized with a trailing slash.
- `token`: a token name matching `^[A-Za-z0-9][A-Za-z0-9_.-]*$`, or `-` for no Access headers.
- `flags`: `insecure` disables upstream TLS verification. Unknown flags warn and are ignored.

Parsing is strict for listen, upstream, and token names. Short malformed lines warn and are skipped, and duplicate listen addresses warn while keeping the first entry.

## Proxy behavior

Each endpoint gets its own plain HTTP listener and `http.Server` with `ReadHeaderTimeout` 10s, `IdleTimeout` 120s, and no read or write timeout, so long-lived streams are not cut off.

Requests are forwarded with `httputil.ReverseProxy`:

- Upstream path prefixes join with the incoming path: upstream `/api/` plus request `/foo` becomes `/api/foo`, request `/` becomes `/api/`, and an empty upstream path leaves the request path unchanged. Query strings are preserved.
- The `Host` header is the upstream host, including a non-default port and omitting the scheme's default port.
- With a stored token, `CF-Access-Client-Id` and `CF-Access-Client-Secret` are set, overriding any incoming values. With token `-`, incoming Access headers pass through untouched. If a referenced token is missing at startup or reload, cfap logs a warning and serves that endpoint without replacing headers.
- Up to 64 idle upstream connections are kept per endpoint for reuse.
- Responses stream with `FlushInterval` set to -1, so SSE and websocket upgrades work without buffering.

## TLS

Upstream verification uses Go's system roots by default. Set `CFAP_CA_BUNDLE` to a PEM file to append extra roots; an unreadable or empty bundle is an error. The `insecure` flag sets `InsecureSkipVerify` for that endpoint only. HTTP/2 is enabled on the cloned default transport.

## Apply and reload

`cfap apply` validates the config first. If a daemon pid is alive under `$CFAP_STATE_DIR/run/cfap.pid`, it sends `SIGHUP`. Otherwise it starts the installed service, or prints that the config is valid and the agent is not installed.

On `SIGHUP`, the daemon parses and builds every new endpoint handler before touching listeners. Existing listen addresses keep their listener and swap handlers atomically. New addresses are bound before old listeners are closed; if any bind fails, newly opened listeners are closed and the previous configuration keeps serving. Removed endpoints shut down gracefully with a bounded timeout, falling back to a hard close.
