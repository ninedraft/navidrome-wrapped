# Navidrome Wrapped local preview

From a clean checkout, run these commands from the repository root. You need Docker Compose with Linux containers, Go 1.27.5, Make, OpenSSL, FFmpeg, `htpasswd`, `unzip`, `jq`, and `curl`.

```sh
./preview/prepare.sh
docker compose -f preview/compose.yaml up -d
./preview/smoke.sh
```

`prepare.sh` runs `make build-plugin` and creates the Linux
service binary, a preview-only plugin package, synthetic tracks, passwords, a
bearer token, and 30-day TLS certificates under Git-ignored `dist/preview-repro/`.
The smoke script initializes a fresh Navidrome database and submits historical
plays through Subsonic. The 2025 fixture spans a history page boundary and both
ends of the report window in Europe/Nicosia. One play belongs to a library the
plugin cannot read, and a third listener has history but no plugin assignment.
The script enables the plugin to backfill both years and signs in through Navidrome and
through the proxy using the same Wrapped SQLite file. It checks the newest
gallery, switching years, the empty state for a third listener, and access to
each listener's cards, exports, and covers. It also checks bookmark return,
invalid credentials, an upstream outage, logout, cross-origin submissions,
forged headers, sign-in rate limiting, session invalidation on restart, bearer
authentication, stale and repeated uploads, the 8 MiB limit, redirect refusal,
retry after HTTP 503, and backend isolation. It also rehearses
[ingest token rotation](../README.md#rotate-the-ingest-token). With collection
paused, it recreates Wrapped after atomically replacing the fixture token,
checks that the old bearer returns 401 and the new one accepts a replay with
204, and compares SQLite dumps before and after the replay. It then resumes
the plugin and waits for fresh uploads from both synthetic listeners.

Navidrome is at `http://127.0.0.1:14533`. Wrapped sign-in is at
`https://wrapped-preview.test:18443`. During the proxy-mode checks, use
`https://wrapped-proxy-preview.test:18443`. Use curl with
`--resolve <hostname>:18443:127.0.0.1` and
`--cacert dist/preview-repro/ca.crt`. If either host port is busy, export
`PREVIEW_NAVIDROME_PORT` or `PREVIEW_HTTPS_PORT` before starting Compose and
running the smoke script. The internal ingest URL always uses port 18443.
The preview uses Docker subnet `172.30.66.0/29`. To run alongside another
preview, also set a unique `COMPOSE_PROJECT_NAME`, an absolute `PREVIEW_DIR`
under `dist/`, and an unused `PREVIEW_SUBNET` and matching `PREVIEW_PROXY_IP`
before running all three commands.

Stop the preview with `docker compose -f preview/compose.yaml down`. The
Navidrome and Wrapped volumes preserve fixture state between starts. The
smoke script queries Wrapped SQLite inside Docker to keep its WAL shared
memory on the same host as the service.
Run the smoke script once per fresh database because it creates the initial
admin and submits the fixture plays.

The preview image provisions `/state` with mode `0700` for fresh Wrapped
volumes. For a reused volume with older permissions, follow the SQLite state
upgrade steps in the [deployment contract](../spec.md#deployment) with both
Wrapped and the smoke script stopped.

The smoke script restores Navidrome mode at the end. In that mode, Wrapped
verifies credentials through an internal HTTPS listener using the preview CA.
The preview uses Basic authentication in proxy mode for the synthetic listeners.
Wrapped shares the proxy's network namespace and binds to loopback. Navidrome
trusts the fixture proxy for externalized authentication. The credential
listener forwards the form POST without identity headers, and the smoke test
checks that a wrong password returns 401 without a session cookie. It also
checks that a certificate signed by the preview CA fails verification when
its hostname does not match. See the
[deployment contract](../spec.md#deployment) and the
[original smoke record](../PREVIEW_SMOKE_TEST.md).

## Production reverse proxy

Use one authentication mode per deployment. Run Wrapped and Nginx in the
same network namespace with `WRAPPED_ADDR=127.0.0.1:8080`. Keep that port
unpublished and restrict who can share the namespace or connect locally.
Serve the report site over HTTPS. On the public HTTPS virtual host, keep
the ingest path private and put only one of the following catch-all
locations alongside this block.

```nginx
location = /api/v1/reports {
    return 404;
}
```

In `WRAPPED_AUTH_MODE=navidrome`, remove client identity and authorization
headers before forwarding to Wrapped.

```nginx
location / {
    proxy_set_header Host $http_host;
    proxy_set_header Remote-User "";
    proxy_set_header Authorization "";
    proxy_pass http://127.0.0.1:8080;
}
```

In `WRAPPED_AUTH_MODE=proxy`, authenticate first and replace the inbound
identity with the exact Navidrome username. This example uses a protected
htpasswd file with matching usernames.

```nginx
location / {
    auth_basic "Navidrome Wrapped";
    auth_basic_user_file /etc/nginx/wrapped.htpasswd;
    proxy_set_header Host $http_host;
    proxy_set_header Remote-User $remote_user;
    proxy_set_header Authorization "";
    proxy_pass http://127.0.0.1:8080;
}
```

Expose `/api/v1/reports` separately on an internal HTTPS listener reachable
by the Navidrome plugin. Forward the plugin's `Authorization` header and
clear `Remote-User` there. See the [Nginx header directives](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_set_header).

For password sign-in, point `WRAPPED_NAVIDROME_URL` at a verified HTTPS
endpoint that lets Navidrome check Subsonic credentials. If that endpoint
is a proxy, omit all identity headers, including any custom
`ExtAuth.UserHeader`, and skip SSO middleware that injects identity for this
route. The preview credential listener forwards only the form content type
and body. Use verified TLS on credential-bearing connections between hosts
and install the issuing CA where required. Navidrome can accept trusted
proxy identity in place of Subsonic credentials. [Navidrome v0.65.0 Subsonic authentication](https://github.com/navidrome/navidrome/blob/v0.65.0/server/subsonic/middlewares.go) · [Externalized authentication](https://www.navidrome.org/docs/usage/externalized-authentication/)

Use access logs that record method, normalized path, and status. Exclude
query strings, headers and bodies from logs and traces, and leave proxy
debug logging off. Check the deployed routes with a test account. A known
wrong Navidrome password must return 401 without a session cookie, and the
correct password must sign in. In proxy mode, a client-supplied identity
without proxy credentials must return 401. An authenticated request must
retain its own identity when it supplies another listener's header. A remote
peer must be unable to connect to the Wrapped backend port.

## Compatibility matrix

Run all pinned images with `./preview/compatibility.sh`, or pass exact versions
as arguments, for example `./preview/compatibility.sh 0.65.0 0.64.2`.
The runner builds the plugin and Linux service once. Each version starts with a
fresh Compose project, volume and copy of the same fixture. Runs use loopback
ports 14535 and 18445 and reuse the test subnet sequentially. Override the host
ports and `PREVIEW_SUBNET` and `PREVIEW_PROXY_IP` together for concurrent runs.
The runner removes its containers and volumes and saves logs, fixture credentials
and Wrapped snapshots in the private, Git-ignored run directory it prints.
It also tests the original package against the private endpoint to verify that
the upload requires an explicit grant. The 0.63.2 and 0.62.0 checks require
HTTP 422 and the specific missing WASM import.

See the [compatibility findings](../NAVIDROME_COMPATIBILITY.md) and
[pinned image digests](navidrome-images.txt).

## Scrobble and queue benchmark

Use the preview prerequisites and a Docker host with cgroup v2. Run each
workload separately so the containers have comparable access to CPU and memory.
The arguments are listener count and plays per listener.

```sh
./preview/capacity.sh 1 5000
./preview/capacity.sh 1 100000
./preview/capacity.sh 1 1000000
./preview/capacity.sh 10 100000
./preview/capacity.sh 100 5000
```

Each run builds Wrapped, starts a fresh Compose project on the pinned Navidrome
v0.65.0 image, and seeds up to one million synthetic rows in its disposable
Navidrome volume. The rows alternate between two fixture tracks and are spaced
27 seconds apart in the 2025 report window. Collection uses the real WASM plugin,
Navidrome task worker and HTTPS ingest. The runner checks that every task
completed and every listener's saved report contains the expected play count and
two resolved tracks.

The benchmark uses loopback ports 14538 and 18448 and subnet 172.30.75.0/29.
Override them with `PREVIEW_NAVIDROME_PORT`, `PREVIEW_HTTPS_PORT`,
`PREVIEW_SUBNET` and `PREVIEW_PROXY_IP`. The runner waits up to three minutes
for the queue after enabling the plugin, then removes its containers and
volumes. The private directory under `dist/capacity.*` holds `result.txt`,
container logs and fixture credentials.

Queue drain is measured from the first enqueue to the last task update in
Navidrome's task database. Worker time is measured from Navidrome's timestamped
task start and finish logs. Use the host timing for the 60-second per-task
budget. The plugin's own duration log can underreport elapsed time.
[Navidrome task limits](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#task) ·
[Wrapped timing issue](https://github.com/ninedraft/navidrome-wrapped/issues/1)

### December 19, 2026 measurements

The Docker VM had two ARM64 vCPUs and 2.91 GiB RAM. CPU is the increase in
cumulative container CPU time across the refresh and queue polling. Peak
memory is the cgroup high-water mark since container start, including fixture
setup and filesystem cache.

| Listeners | Plays per listener | Worker seconds (min / median / max) | Queue drain (s) | CPU seconds (Navidrome / Wrapped) | Peak MiB (Navidrome / Wrapped) |
|---:|---:|---:|---:|---:|---:|
| 1 | 5,000 | 0.454 | 0.454 | 3.85 / 0.02 | 183.7 / 19.5 |
| 1 | 100,000 | 5.175 | 5.176 | 7.98 / 0.02 | 229.6 / 19.0 |
| 1 | 1,000,000 | 50.053 | 50.053 | 53.95 / 0.02 | 1,057.1 / 18.5 |
| 10 | 100,000 | 5.160 / 5.829 / 6.988 | 60.557 | 66.65 / 0.05 | 414.1 / 18.9 |
| 100 | 5,000 | 0.195 / 0.293 / 0.486 | 28.985 | 31.82 / 0.34 | 295.2 / 28.2 |

All five workloads saved the expected reports. Relative to the 5,000-play
baseline, a 100,000-play refresh took about 11 times as long. Ten of those
refreshes took about a minute to drain with one worker. A separate million-play
run drained in 58.458 seconds, within about two seconds of the worker limit,
and peaked at 1.30 GiB in Navidrome. These observations cover two distinct
tracks per listener on one VM. Larger libraries and slower or busier servers
can change the result.

## SQLite ingest recovery rehearsal

Run from the repository root with Go and Docker. The container uses its own
loopback network and a fresh 32 MiB RAM-backed state directory.

```sh
CGO_ENABLED=0 GOOS=linux go build -o dist/recovery-wrapped ./cmd/navidrome-wrapped
docker run --rm --network none --read-only --platform "linux/$(go env GOARCH)" \
  --tmpfs /state:rw,noexec,nosuid,size=32m,mode=0700 \
  --mount "type=bind,src=$PWD/dist/recovery-wrapped,dst=/navidrome-wrapped,readonly" \
  --mount "type=bind,src=$PWD/preview/recovery.py,dst=/recovery.py,readonly" \
  python:3.13-slim python /recovery.py
```

The runner fills the tmpfs and checks that ingest returns HTTP 500 and logs
`SQLITE_FULL` without fixture credentials or report contents. It then frees
space and restarts Wrapped. A fixture-only SQLite trigger forces uncommitted
pages into the WAL during the next replacement, allowing the runner to kill
the service while the original report is still committed. After each restart
it checks SQLite integrity, foreign keys, the full JSON export, and the sole
referenced cover. It also checks that a successful retry replaces the report
and reclaims the old cover, and that replay and stale uploads preserve the
replacement. The final clean shutdown allows the operator `diagnose` check
to run against the standalone database.

## Synology loopback preview

Run `./preview/synology.sh` with the same prerequisites as the compatibility
matrix. The preview extracts the service, plugin, and lifecycle scripts from
the SPK for the Docker host's architecture. It starts Wrapped under a dedicated
unprivileged identity with a fixture token. Navidrome v0.65.0 shares the service's
network namespace and uploads over HTTP on `127.0.0.1:18080`. The HTTPS proxy
uses the group-restricted report socket. The run checks on-load backfill,
nightly schedule registration, ingest authorization and size limits, stale
uploads, redirect refusal, report ownership, and fixture secret redaction.
A peer on the bridge network can reach Navidrome and gets a connection refusal
on the ingest port. The run restarts Wrapped on port `8080` through the packaged
script, verifies the saved report and token, and checks that Navidrome uploads
fresh reports over the new port. Logs are written under `dist/synology-preview.*`.
