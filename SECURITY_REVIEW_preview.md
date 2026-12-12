# Navidrome Wrapped preview security review

Reviewed `dcdf25b` on December 11, 2026. Scope covered the Wrapped service, its SQLite snapshot and cover storage, and the plugin targeting Navidrome v0.65.0. The review used source inspection, the existing HTTP and plugin tests with synthetic listeners and temporary databases, lint, and host and WASI dependency scans.

The service relies on the proxy to establish listener identity. Local tests passed for report ownership, including shared covers, and for ingest authentication and transactional replacement. WR-1 through WR-4 were closed for the isolated Navidrome v0.65.0 preview on December 12, 2026. WR-1 remains a gate for enabling access in any other deployment. [Deployment contract](spec.md#deployment)

## Findings

| ID | Severity | Confidence | Finding |
| --- | --- | --- | --- |
| WR-1 | High if the boundary is misconfigured | High | The isolated preview enforces the proxy identity boundary. Other deployments depend on their proxy and network settings. |
| WR-2 | Low | High | Ingest rejects generation times more than five minutes ahead of the service clock. The preview audit found no affected snapshots. |
| WR-3 | Low | High for the affected code path | The running service and installed WASI plugin use Go 1.27.5. GO-2026-7037 was absent from both rescans. |
| WR-4 | Low if the proxy streams uploads without deadlines | High | The backend enforces a 20-second deadline for reading each request, including the ingest body. |

### WR-1. Report identity depends on proxy isolation

The report routes derive the username from `Remote-User` and match it with the requested report UUID and year. The service defaults to `127.0.0.1:8080` and accepts a configurable bind address. It has no separate authentication of the proxy connection. A client able to supply the trusted identity to the backend could read that listener’s report, downloads, and covers once it has the report URL. See [report identity handling](internal/reports/http.go#L40), [ownership queries](internal/storage/queries/reports.sql#L1), and [backend bind configuration](cmd/navidrome-wrapped/main.go#L64).

Keep the backend on a proxy-only listener or network. Configure the proxy to overwrite `Remote-User` with the authenticated Navidrome username on every report route and to strip it from ingest. Verify the backend remains inaccessible from outside that boundary before enabling preview access. [Deployment contract](spec.md#deployment)

Verified on the local Navidrome v0.65.0 and Nginx 1.28.3 preview described in [the smoke test](PREVIEW_SMOKE_TEST.md). The fixture proxy uses HTTP Basic authentication with the two Navidrome listener names.

| Check | Observed result |
| --- | --- |
| Backend isolation | Wrapped shares the proxy network namespace via Compose `network_mode: service:proxy` and binds to `127.0.0.1:8080` without publishing the backend port. The proxy could connect to that listener. TCP connections from the Navidrome container and from the host to the backend port were refused. The preview HTTPS port was published on host loopback only. |
| Report identity and caching | Nginx sets upstream `Remote-User` to `$remote_user` after Basic authentication. For HTML, JSON, CSV, and cover URLs for both listeners, an authenticated owner request with a non-account marker in the incoming identity header returned `200`, a request authenticated as the other listener returned `404`, and an unauthenticated request returned `401`. The Wrapped `200` and `404` responses carried `Cache-Control: private, no-store`. The two 2026 reports referenced the same cover digest, and the ownership check held in both directions. |
| Ingest identity and credentials | The effective Nginx configuration on the exact ingest route sets upstream `Remote-User` to an empty value and passes `$http_authorization` as `Authorization`. A POST without a bearer token returned `401`. A POST with the fixture token and an empty JSON object reached payload validation and returned `400`. The sampled proxy and service logs included the ingest requests and contained none of the fixture authorization values. |

[Docker Compose network mode](https://docs.docker.com/reference/compose-file/services/#network_mode) · [Nginx upstream header behavior](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_set_header)

### WR-2. Future timestamps can indefinitely suppress newer collections

The reviewed version accepted a client-supplied generation timestamp through year 9999. SQLite replaces a snapshot only when the submitted timestamp strictly exceeds the stored one. A misconfigured uploader clock, or misuse of a valid ingest token, could cause ordinary refreshes for that listener and year to receive `204` while leaving the future-dated snapshot in place. See [snapshot upsert](internal/storage/queries/ingest.sql#L9).

Ingest now returns `400` before writing when `generated_at` is more than five minutes ahead of the service clock. Fixed-clock HTTP tests verify that a timestamp one millisecond beyond the limit leaves the stored snapshot intact and that a subsequent upload at the boundary replaces it. Valid equal and older retries and historical backfills return `204`. [Validation](internal/ingest/payload.go) · [Ingest contract](spec.md#ingest)

A read-only audit of a verified copy of the active preview SQLite database and WAL on December 12, 2026 at 09:02:44 UTC found three snapshots and zero above the five-minute limit. The latest stored generation was `2026-12-12T04:00:00.057Z`.

### WR-3. Media-type parsing used an affected Go standard library version

The ingest handler calls `mime.ParseMediaType` on the request `Content-Type` after checking the bearer token. The Go 1.27.4 parser allocates maps for continuation parameters in the path addressed by GO-2026-7037. The scanner classifies the advisory as an imported-package result because the advisory’s listed symbols cover HTTP, multipart, and proxy callers. Source inspection confirms the service calls the parser directly. The token requirement and HTTP header limit constrain exposure. See [ingest request validation](internal/ingest/http.go#L21) and the [Go advisory](https://vuln.go.dev/ID/GO-2026-7037.json).

Commit `e02c90b` raised the minimum Go version to 1.27.5, which includes the media-type parser fix. [Go advisory](https://pkg.go.dev/vuln/GO-2026-7037) · [Go 1.27.5 release history](https://go.dev/doc/devel/release#go1.27.minor)

On December 12, 2026, `make build-service build-plugin` rebuilt `dist/navidrome-wrapped` and `dist/navidrome-wrapped.ndp` with `go1.27.5 darwin/arm64`. `go version -m` confirmed Go 1.27.5 for the service. `unzip -t` verified the plugin archive, and Node.js compiled the extracted module and confirmed Go 1.27.5 in its WebAssembly `producers` section. `go test ./...` and `mise exec -- golangci-lint run ./...` passed with `golangci-lint 2.16.0` and `mise 2026.12.6`.

Both source scans used `govulncheck v1.7.0` with `https://vuln.go.dev` at database revision `2026-12-11 21:51:05 UTC` and the Go 1.27.5 standard library.

| Command | Result |
| --- | --- |
| `govulncheck -show verbose ./...` | Exit 0. No findings across nine root packages on `darwin/arm64`. |
| `GOOS=wasip1 GOARCH=wasm govulncheck -show verbose ./navidrome-plugin` | Exit 0. No findings for the WASI plugin. |

GO-2026-7037 and all other baseline advisories were absent from both scans. A repeat scan of `f77dec1` on the host and for WASI also found no vulnerabilities. The live artifact versions are recorded below.

### WR-4. Backend request reads have a 20-second deadline

The Go HTTP server gives headers 5 seconds and the full request, including the body, 20 seconds. The ingest handler reads the full authorized body before decoding or writing to SQLite. With a disposable SQLite database, an authorized HTTP/1.1 request that supplied valid JSON but left one declared byte unsent returned HTTP 400 after 20.002 seconds. The database had zero report and listener rows afterward. [Server configuration](cmd/navidrome-wrapped/main.go#L67) · [Deployment contract](spec.md#deployment)

On December 12, 2026, the rebuilt backend behind the Navidrome v0.65.0 and Nginx 1.28.3 preview returned HTTP 204 in 29 ms for a valid historical snapshot padded to exactly 8 MiB. The fixture used an older generation to preserve the saved snapshot. The proxy returned HTTP 413 at 8 MiB plus one byte, and missing or incorrect bearer credentials returned HTTP 401. Nginx buffers the entire upload before forwarding it, so client-to-proxy read time falls outside the backend budget. [Nginx request buffering](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_request_buffering)

## Verified locally

| Area | Evidence |
| --- | --- |
| Private reports | `TestPrivateReports` returned `200` for owner HTML, JSON, CSV, and PNG cover requests. It returned `404` for another listener’s report URLs and rejected cross-listener access in both directions when two reports referenced one deduplicated cover. Missing and duplicate identity headers returned `401`. Report responses carried `Cache-Control: private, no-store`. [Tests](internal/reports/http_test.go#L97) |
| Ingest | `TestUploadHTTPValidation` returned `401` for missing or invalid bearer credentials, `413` for an upload one byte over 8 MiB, and `204` at 8 MiB for valid JSON. `TestUploadSnapshotReplacement`, `TestConcurrentUploadsKeepNewestSnapshot`, and `TestUploadCoverReplacement` verified idempotence, stale upload handling, transactional rollback on a forced write failure, concurrent ordering, and cover reference preservation. [Tests](internal/ingest/http_test.go#L88) |
| Cover normalization | Source checks base64 and byte limits, then format and dimensions with `DecodeConfig` before decoding pixels. The service re-encodes accepted JPEG, PNG, and static WebP, with WebP normalized to PNG. Tests cover resizing, removal of trailing bytes, omission of invalid covers, and successful report commits when covers are omitted. [Normalizer](internal/ingest/cover.go#L25) · [Go image guidance](https://pkg.go.dev/image#hdr-Security_Considerations) |
| Plugin scope | The callback enumerates assigned listeners and uses each listener for scrobble retrieval, Matcher, and cover calls. The manifest declares user and library access. Navidrome applies the configured user and library grants. The plugin requires HTTPS and disables redirects. With `requiredHosts` omitted, the manifest permits public addresses without pinning a specific host. A private deployment needs an explicit hostname and IP or CIDR grant. [Callback](navidrome-plugin/main.go#L39) · [Upload](navidrome-plugin/upload.go#L51) · [Manifest](navidrome-plugin/manifest.json#L32) · [Navidrome v0.65.0 plugin API](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md) |
| Credentials | The service compares token hashes in constant time and emits a generic authentication error. The plugin retry test puts a sentinel token in mock host errors and response bodies and checks that the returned error excludes it. The callback logs the sanitized error. [Service check](internal/ingest/http.go#L18) · [Plugin test](navidrome-plugin/upload_test.go#L54) |

## Baseline tooling and advisory triage

Go `go1.27.4 darwin/arm64`, `govulncheck v1.7.0` with the Go vulnerability database updated at `2026-12-10 21:46:02 UTC`, and `golangci-lint 2.16.0` via `mise 2026.12.0`.

| Command | Result |
| --- | --- |
| `go test -race -timeout=90s ./internal/ingest ./internal/reports` | Passed. |
| `go test -race -count=1 -timeout=90s -v ./internal/ingest ./internal/reports ./navidrome-plugin` | Passed. The plugin callback test uses the real ingest and report handlers with a mocked Navidrome host. |
| `go test ./...` | Passed. |
| `mise install --locked golangci-lint` and `mise exec -- golangci-lint run ./...` | Passed with temporary mise cache, data, and state directories after the default lock path was denied. Zero lint issues. |
| `govulncheck ./...` and `govulncheck -show verbose ./...` | Exit 3. Two symbol-level alerts and four package-level alerts on the host. |
| `GOOS=wasip1 GOARCH=wasm govulncheck ./navidrome-plugin` | Exit 0. No symbol-level alerts and six package-level alerts. |

- **GO-2026-7038** applies when legacy JSON error semantics are enabled. Wrapped’s ingest uses default v2 error semantics and adds `RejectUnknownMembers`. The local production paths reviewed contain no legacy JSON decode option. The scanner also showed encoding paths, outside the advisory’s decoding condition. [Go advisory](https://vuln.go.dev/ID/GO-2026-7038.json)
- **GO-2026-7052** affects Go reverse proxies that forward trailers from an untrusted backend. The live report and ingest proxy runs Nginx 1.28.3 and forwards to Wrapped over loopback. Wrapped uses an HTTP mux and serves its own responses. The advisory does not apply to this proxy path. [Go advisory](https://pkg.go.dev/vuln/GO-2026-7052)
- The other host package-level alerts were GO-2026-7051, GO-2026-7049, and GO-2026-7039. The scanner did not identify affected calls for those advisories. GO-2026-7037 is covered in WR-3. [Go vulnerability management](https://go.dev/doc/security/vuln/)

## Live plugin and service verification

The OrbStack preview ran Navidrome v0.65.0 (`b2debbb3`) and Nginx 1.28.3. Nginx published HTTPS on host loopback only. Wrapped shared the Nginx network namespace and bound to `127.0.0.1:8080`. The two-listener report access tests and ingest limits above apply to this deployment. [Preview smoke test](PREVIEW_SMOKE_TEST.md)

The installed plugin initially used Go 1.27.4. It was replaced with the WASI module built from `f77dec1` by `make build-plugin`, with the preview's host allowlist applied to the package manifest. The WebAssembly producer metadata reported Go 1.27.5. Navidrome's admin API reported the installed archive SHA-256 as `c2f2759c0f6380feaa09640874091ef1bf89614db2d4018a919706b7cd41790f`.

The running Linux service executable matched the local preview binary at SHA-256 `7634c1f9c12f9b95a31f52e05b46c0ede9472ac2def3748f49b425a07a1a864c`. Its build metadata reported Go 1.27.5 and revision `14561d8` with local changes. WR-4 records the live acceptance checks for that deployment.

| Check | Observed result |
| --- | --- |
| Listener and library grants | The live admin API listed only Listener B and library 1. The manifest grants library metadata access with filesystem access disabled. The on-load refresh uploaded through the proxy and the nightly schedule registered after the original settings were restored. |
| Destination grant | From Navidrome, `wrapped-preview.test` resolved to the proxy's private IPv4 address `172.30.65.4` and an IPv6 address. With only the hostname in the manifest, the on-load upload failed at transport and Nginx recorded no POST. Adding the explicit IPv4 grant let the POST reach ingest, where the disposable bearer returned HTTP 401. The restored preview settings then returned HTTP 204. No IPv6 address was granted. |
| Credential redaction | The sampled Navidrome logs contained the generic transport and HTTP 401 messages and neither bearer value. Nginx logged the HTTP 401 and 204 requests without either bearer value. The Wrapped service emitted no log lines during the check. The disposable bearer was replaced with the original fixture configuration. |

[Navidrome v0.65.0 plugin HTTP and library permissions](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#host-services) · [Ingest authentication](internal/ingest/http.go#L18)
