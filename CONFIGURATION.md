# Navidrome Wrapped configuration

This reference covers the Wrapped service and plugin for Navidrome v0.65.0.
See the [quick start](README.md#quick-start-for-an-existing-navidrome-server) for installation and the [deployment specification](spec.md#deployment) for reverse proxy rules.

## Service environment

Set these variables in the service process environment before startup. Restart
the service to load a changed environment or ingest token.

| Variable | Required or default | Accepted value |
| --- | --- | --- |
| `WRAPPED_DB_PATH` | Required | Path to the writable SQLite file. Relative paths resolve from the service's working directory. Create the parent directory before startup. Wrapped creates the database if needed and applies migrations at startup. |
| `WRAPPED_INGEST_TOKEN_FILE` | Required | Path to a file readable by the service user. The contents must match the plugin's `ingest_token` after trimming. |
| `WRAPPED_AUTH_MODE` | `navidrome` | `navidrome` for Wrapped sign-in or `proxy` for an authenticating reverse proxy. An empty value selects `navidrome`. |
| `WRAPPED_NAVIDROME_URL` | Required in `navidrome` mode | Absolute HTTPS base URL with a hostname, optional port and optional base path. URL credentials, query strings (including an empty `?`), and fragments are rejected. Wrapped appends `/rest/getUser`. Proxy mode ignores this variable. |
| `WRAPPED_ADDR` | `127.0.0.1:8080` | TCP bind address in `host:port` form. Bracket IPv6 literals. With a report socket, use an unscoped literal loopback IP and a numeric port from 1 to 65535, such as `127.0.0.1:8080` or `[::1]:8080`. |
| `WRAPPED_REPORT_SOCKET` | Unset | Optional absolute path for the report Unix socket. Leave unset to serve ingest and report routes on the TCP listener. When set, TCP serves ingest only and the socket serves reports, sign-in, exports, and covers. |
| `WRAPPED_PROBE_ADDR` | Unset | Optional separate operator TCP listener. Use an unscoped literal loopback IP and a nonzero port, such as `127.0.0.1:8081` or `[::1]:8081`. |

**SQLite state.** On Unix, the service user must own the immediate parent
directory with mode `0700`. Existing database, `-wal`, `-shm`, and `-journal`
files must be regular files owned by that user with mode `0600` and one hard
link each. The database directory and these files cannot be symlinks. Wrapped
sets umask `0077` before opening SQLite. Keep ancestor directories and ACLs
under trusted control. On non-Unix systems, use the host's file permissions
to protect the state. The offline `listeners` commands use `WRAPPED_DB_PATH`
and require an existing, migrated database. [Offline listener maintenance](README.md#offline-listener-maintenance)

**Ingest token.** Generate a random shared secret such as the 64 hex characters
produced by `openssl rand -hex 32`. The service and plugin trim surrounding
whitespace, including a final LF or CRLF, and reject blank tokens and embedded
CR or LF. Keep the token file private, with mode `0600` when the service user
owns it. Enter only the secret in the plugin UI. The plugin adds the `Bearer`
prefix when it sends the HTTP header. [Token rotation](README.md#rotate-the-ingest-token)

**Report socket.** The immediate parent must already exist as a directory,
deny group writes and all access to other users, and allow the service account
to create the socket. Use `0750` with a trusted proxy group or `0700` when the
proxy runs under the same account. Wrapped creates the socket with mode
`0660`. For group access, make sure the socket inherits the trusted group and
the proxy can traverse the parent directories. The path must be unused at
startup. Confirm the old process has stopped before removing a stale socket.

**Operator probes.** Set `WRAPPED_PROBE_ADDR=127.0.0.1:8081` and run the
checks from the service's host or container network namespace. Keep this
listener out of public reverse proxy and port forwarding configurations.
The same probe address works with either a shared TCP backend or a separate
report socket.

```sh
curl -fsS http://127.0.0.1:8081/healthz
curl -fsS http://127.0.0.1:8081/readyz
```

Both responses have empty bodies. Liveness returns HTTP 200 without contacting
Navidrome or SQLite. Readiness returns HTTP 200 when it can read the initialized
SQLite report table within one second, or HTTP 503 when the check fails. The
listener starts after successful storage initialization.

## Authentication and startup examples

Run `./navidrome-wrapped check-config` with the service's environment, working
directory, and user account to validate the configuration before startup. It
checks the token file, authentication settings, listener addresses, and state
and socket paths. A valid configuration prints `Configuration is valid.` and
exits with status 0. Configuration errors exit with status 2. Database access,
migrations, listener binding, and upstream TLS connections are deferred to
normal service operation.

Run `./navidrome-wrapped diagnose` with the same environment and service
account to print the version and check configuration, state permissions, SQLite
integrity, and upstream TLS. Keep Wrapped and other SQLite clients stopped for
the entire check, or point `WRAPPED_DB_PATH` at a standalone
[backup snapshot](BACKUP_RESTORE.md#back-up). The command opens SQLite read-only
and skips it if journal sidecars are present. It allows ten seconds for SQLite
and five seconds for a direct, certificate-verified TLS handshake with
Navidrome. The handshake sends no credentials or HTTP request and is skipped
in proxy authentication mode. Output excludes paths, URLs, credentials, and
report data. Exit status is 0 when checks pass, 1 for a failed database or TLS
check, and 2 for invalid configuration or state permissions.

Run the examples from the directory containing `navidrome-wrapped`, as its
service user. Create the private state directory and token once.

```sh
umask 077
mkdir -m 700 state
(set -C; openssl rand -hex 32 > state/ingest-token)
```

### Navidrome sign-in over a TCP backend

Leave `WRAPPED_AUTH_MODE` and `WRAPPED_REPORT_SOCKET` unset. Terminate browser
TLS at the reverse proxy and preserve the public `Host` header including any
nondefault port. Wrapped verifies credentials over HTTPS, using a certificate
trusted by the service host. If Navidrome uses externalized authentication,
ensure this upstream endpoint verifies Subsonic credentials. Replace the
example URL with your Navidrome base URL and include its base path if set.
[Nginx example](deploy/nginx.conf) · [Proxy rules](spec.md#deployment)

```sh
WRAPPED_DB_PATH="$PWD/state/wrapped.sqlite" \
  WRAPPED_INGEST_TOKEN_FILE="$PWD/state/ingest-token" \
  WRAPPED_NAVIDROME_URL=https://navidrome.example.com/music \
  ./navidrome-wrapped
```

### Proxy sign-in with a split listener

Use a private report socket and a loopback ingest port. As shown, the proxy
must run under the service account to reach the socket. For a separate proxy
account, use the trusted group setup above. Configure the HTTPS proxy to
authenticate every report request and overwrite `Remote-User` with exactly
one nonblank Navidrome username. Wrapped rejects multiple header values and
comma-separated identities. Keep the ingest route off the public virtual host
and give the plugin a trusted HTTPS route to the ingest listener, or use the
packaged DSM loopback variant on the same host. [Split listener proxy example](preview/nginx.synology.conf)

```sh
mkdir -m 700 run
WRAPPED_DB_PATH="$PWD/state/wrapped.sqlite" \
  WRAPPED_INGEST_TOKEN_FILE="$PWD/state/ingest-token" \
  WRAPPED_AUTH_MODE=proxy \
  WRAPPED_ADDR=127.0.0.1:18080 \
  WRAPPED_REPORT_SOCKET="$PWD/run/http.sock" \
  ./navidrome-wrapped
```

The container image supplies `0.0.0.0:8080`, `/state/wrapped.sqlite`, and
`/run/secrets/ingest-token` for the TCP address, database and token path
respectively. The Compose and systemd examples set their own bind and file
settings. The experimental DSM 7 package uses proxy auth, a report socket
under the package's `var/run/` directory, and `127.0.0.1:18080` for ingest.
Its `var/private/ingest-port` file can select another port from 1 to 65535.
Use the same port in the plugin's ingest URL. [Container](README.md#production-container-image) · [Compose](README.md#docker-compose-deployment) · [systemd](README.md#linux-systemd-deployment) · [DSM](README.md#synology-dsm-7)

## Navidrome plugin

Enable Navidrome's `Plugins.Enabled` and `EnableScrobbleHistory`. The
environment equivalents are `ND_PLUGINS_ENABLED` and
`ND_ENABLESCROBBLEHISTORY`. Install the `.ndp` in `Plugins.Folder`, which
defaults to `plugins` under `DataFolder`. In the Navidrome Plugins UI, assign
the opted-in listeners and grant access to eligible libraries. Each listener
also needs access to those libraries in Navidrome. [Navidrome v0.65.0 plugin APIs](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md) · [Navidrome configuration options](https://www.navidrome.org/docs/usage/configuration/options/)

| Setting | Required or default | Accepted value and example |
| --- | --- | --- |
| `ingest_url` | Required | Full upload URL including `/api/v1/reports`, for example `https://wrapped.example.com/api/v1/reports`. The standard plugin requires HTTPS. The DSM variant accepts HTTP or HTTPS with literal `127.0.0.1` or `[::1]`, for example `http://127.0.0.1:18080/api/v1/reports`. Both reject missing hosts, URL credentials, and fragments, and decline redirects. |
| `ingest_token` | Required | The secret from `WRAPPED_INGEST_TOKEN_FILE`, entered as one nonempty line. |
| `report_timezone` | `UTC` | IANA timezone name such as `Europe/Nicosia`. Empty uses `UTC`. `Local` and unknown names are rejected. The timezone determines the report year, month boundaries, and the January 1 and December 1 cutoffs. The nightly schedule remains at 04:00 Navidrome server time. |
| `report_year` | Current year in the report timezone | Optional integer from 1 through the current year in that timezone. Set it before enabling the plugin to backfill a year such as `2025`, then clear it after verifying the refresh. Nightly runs always use the current year. |

The plugin trims surrounding whitespace in settings. It validates the
timezone and on-load year when scheduling a refresh, and validates the
ingest URL and token when processing each listener's job. The upload route
must accept `POST /api/v1/reports` and forward the authorization header.

### Private ingest endpoint grants

The default standard manifest allows public endpoints. If the ingest
hostname resolves to a private address from Navidrome, add the hostname and
the resolved IP or a covering CIDR to `permissions.http.requiredHosts` in
`navidrome-plugin/manifest.json` before running `make build-plugin`. In the
example below, Navidrome resolves `wrapped.example.com` to `192.168.1.10`.
Replace the `http` object inside `permissions` and retain the other permission
entries. Navidrome checks the resolved address when it connects.
[Navidrome v0.65.0 HTTP host permissions](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#http)

```json
{
  "reason": "Upload yearly reports to the configured HTTPS ingest endpoint",
  "requiredHosts": ["wrapped.example.com", "192.168.1.10"]
}
```

The DSM build grants only `127.0.0.1`. To use `[::1]`, the plugin package must
explicitly grant `::1` and Wrapped must listen on the matching IPv6 address
and port. The shipped DSM service script uses IPv4 loopback.
