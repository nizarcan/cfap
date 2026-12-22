# Tokens and service management

## Token storage

Tokens are stored as two credentials under the service name `CFAP_KEYCHAIN_PREFIX` + token name (default prefix `cf-access-`), with accounts `client-id` and `client-secret`.

- **macOS**: the login Keychain through `/usr/bin/security`. Reads use `find-generic-password -s <service> -a <account> -w`; exit code 44 maps to missing. Writes use `security -i` with the hex-encoded value on stdin (`add-generic-password -U -a <account> -s <service> -X <hex>`), so the secret never appears in argv, followed by a readback check. Deletes use `delete-generic-password` and ignore exit code 44.
- **Linux**: `secret-tool` from libsecret. Lookups use `secret-tool lookup service <service> account <account>`, writes pipe the value on stdin to `secret-tool store --label=... service <service> account <account>`, and deletes use `secret-tool clear service <service> account <account>`. A missing `secret-tool` or lookup failure returns a clear error; a missing item maps to not found.

`cfap token set <name>` prompts with hidden input for the client id and secret, stores both, and applies the config. `cfap token list` prints each token referenced by endpoints as `ok` or `missing`. If the backend is unavailable, it exits with a clear error.

## macOS launchd

`cfap install` renders `~/Library/LaunchAgents/<label>.plist` with `ProgramArguments` `[cfap, run]`, the `CFAP_*` environment, `RunAtLoad`, `KeepAlive` on unsuccessful exit, `ThrottleInterval` 30, `ProcessType` Background, and stdout/stderr appended to `$CFAP_STATE_DIR/logs/cfap.log`. Values are XML-escaped and the plist is checked with `plutil -lint` when available.

The executable path stays on its stable symlink path (for example a package-manager bin link) instead of resolving symlinks. Install boots out an existing copy, then bootstraps `gui/<uid>` with retries. `status` reads `launchctl print`, including the pid when present. `apply`/`start` use `launchctl kickstart`, and `uninstall` boots out and removes the plist.

## Linux systemd

`cfap install` writes `~/.config/systemd/user/<label>.service` with:

- `ExecStart=<cfap> run` and `ExecReload=/bin/kill -HUP $MAINPID`
- `Restart=on-failure`, `RestartSec=30`
- `NoNewPrivileges=yes`, `PrivateTmp=yes`, `UMask=0077`
- `CFAP_*` environment lines
- `StandardOutput=append:<log>` and `StandardError=append:<log>`

Install runs `systemctl --user daemon-reload` and `systemctl --user enable --now <label>.service`. Uninstall runs `systemctl --user disable --now`, removes the unit, and reloads. Status uses `systemctl --user show` for load state, active state, and main pid; start uses `systemctl --user start`. A missing `systemctl` returns a clear error.

## Files and permissions

- Config file and its directory: `0600` file, `0700` directory when created.
- State directories (`$CFAP_STATE_DIR`, `logs/`, `run/`): `0700`.
- Log file and pid file: `0600`.
- `cfap test` probes `http://host:port/` with a 10s timeout and no redirect following. `0.0.0.0` maps to `127.0.0.1` and `[::]` to `[::1]`. No response, Access login redirects, 403, and 5xx fail with exit 1; other redirects and 2xx/4xx responses pass.
