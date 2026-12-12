# Navidrome Wrapped authentication and session security review

December 12, 2026 · Reviewed `5fa31d1` against the Navidrome v0.65.0 target.

The highest-severity risk is conditional. In proxy mode, a reachable backend or a proxy that passes through untrusted identity headers can expose a listener's reports. A reassigned username inherits its predecessor's saved reports. In Navidrome mode, a Wrapped session continues to work after upstream credentials are revoked until its one-hour expiry. The disposable SQLite check also confirmed that a conventional umask can leave report data readable by other local users if the database directory is accessible to them.

## Scope and trust boundaries

- Browser sign-in and logout, Navidrome credential verification, and the in-memory session store. [Form routes](internal/auth/http.go#L64) · [Upstream client](internal/auth/navidrome.go#L24) · [Session store](internal/auth/sessions.go#L14)
- Proxy-provided identity and report ownership for the landing page, HTML, JSON, CSV, ZIP, and cover images. [Identity selection](internal/auth/http.go#L53) · [Routes](internal/reports/http.go#L24) · [Ownership queries](internal/storage/queries/reports.sql#L1)
- Ingest bearer authentication, listener mapping and private SQLite storage. [Ingest handler](internal/ingest/http.go#L19) · [Listener mapping](internal/storage/queries/ingest.sql#L1) · [SQLite open](internal/storage/sqlite.go#L13)
- Checked-in preview and production deployment instructions. [Preview proxy](preview/nginx.conf) · [Preview networking](preview/compose.yaml) · [Deployment contract](spec.md#deployment)

The review used static tracing, the existing Go test suite, race tests, a disposable database startup, lint, dependency scans, and upstream references. The running production proxy, live browser behavior, and container images were outside the validation scope. The previous preview review is separate evidence for its tested topology. [December 12 preview review](SECURITY_REVIEW_preview.md)

## Findings

| ID | Severity | Confidence | Finding | CWE |
| --- | --- | --- | --- | --- |
| AUTH-1 | High, conditional | High | Proxy mode relies on network isolation and header replacement to establish identity | CWE-345 |
| AUTH-2 | Medium | High | Reused usernames inherit retained reports in both modes | CWE-863 |
| AUTH-3 | Medium | High | Upstream account changes leave Wrapped sessions usable for up to one hour | CWE-613 |
| AUTH-4 | Medium, local | High | SQLite files can be readable by other local users | CWE-732 |
| AUTH-5 | Medium | Medium | Wrapped can concentrate failed logins into a shared upstream rate-limit bucket | CWE-307 |
| AUTH-6 | Low, conditional | High | A weak configured ingest token grants write access across listeners | CWE-1391 |

### AUTH-1. Proxy mode trusts the identity header at the backend

**Evidence and impact.** `Auth.Username` accepts one nonempty, comma-free `Remote-User` header in proxy mode. The service uses a configurable TCP address and performs no independent peer authentication. If the backend becomes reachable by an untrusted client or the edge proxy preserves a client-supplied identity, Wrapped accepts that identity for report reads. The landing page resolves the latest report for that identity, so its UUID is no additional security boundary. The checked-in preview keeps the backend on loopback in the proxy's namespace and replaces the header after Basic authentication. A previous local smoke test verified those controls for that topology. [Header trust](internal/auth/http.go#L53) · [Listener](cmd/navidrome-wrapped/main.go#L79) · [Landing page](internal/reports/http.go#L41) · [Verified preview boundary](SECURITY_REVIEW_preview.md#wr-1-report-identity-depends-on-proxy-isolation)

**Mitigation.** Require verified backend isolation and header replacement for every production route before enabling proxy mode. Prefer a permission-restricted Unix socket for a colocated proxy or authenticated transport across hosts. Strip identity headers from the ingest route. In password mode, also ensure the configured Navidrome endpoint actually validates the submitted credentials. Navidrome v0.65.0 can use a trusted external identity before considering the Subsonic token. A credential-verification route should strip any injected identity and reject an incorrect password for a known fixture account. [Deployment contract](spec.md#deployment) · [Navidrome v0.65.0 authentication middleware](https://github.com/navidrome/navidrome/blob/v0.65.0/server/subsonic/middlewares.go) · [Navidrome external authentication](https://www.navidrome.org/docs/usage/externalized-authentication/)

### AUTH-2. Reused usernames inherit retained reports

**Evidence and impact.** The listener table keys identity by `navidrome_username` with `NOCASE` collation. Ingest reuses that row, and reads check the authenticated username against the same mapping. If an administrator deletes or renames a listener and later assigns the username to a different person, that person's valid sign-in can expose the prior listener's HTML, exports, and covers. The new account can discover those reports from `/` before any refresh for it. The specification requires a manual mapping update before username reuse. [Listener schema](internal/migrator/migrations/00001_initial_schema.sql#L2) · [Ingest mapping](internal/storage/queries/ingest.sql#L1) · [Report authorization](internal/storage/queries/reports.sql#L1) · [Password identity](internal/auth/navidrome.go#L80) · [Account mapping contract](spec.md#listener-identity)

**Mitigation.** Assign report ownership to an immutable account ID when the trusted identity source and ingest can both supply it. Until then, reserve historical usernames or detach the old mapping and revoke its sessions before reassigning it. Apply the operational rule in both authentication modes.

### AUTH-3. Upstream revocation does not reach existing Wrapped sessions

**Evidence and impact.** The application checks Navidrome credentials at login and then stores the username and an absolute expiry with the token digest. Report requests consult the local session map. A Navidrome password reset, account deletion, or upstream sign-out leaves existing Wrapped cookies usable until their original expiry, even if the user could no longer sign in. Wrapped logout revokes the presented cookie, and a service restart invalidates every local session. Continued access requires possession of an already valid cookie. The spec separately defines plugin assignment removal as stopping future refreshes and keeping snapshots. [Login and logout](internal/auth/http.go#L94) · [Session lookup and expiry](internal/auth/sessions.go#L56) · [Assignment behavior](spec.md#report-access-and-deletion)

**Mitigation.** Add a way to invalidate every Wrapped session for an account on offboarding or credential compromise. When the deployment can supply a trusted revocation event, use it to revoke immediately. Document the remaining one-hour window and the service restart option until account-level revocation is available. [OWASP session expiration guidance](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html#session-expiration)

### AUTH-4. SQLite permissions depend on the directory and process umask

**Evidence and impact.** Wrapped passes the configured path to the SQLite driver with WAL enabled. It sets neither a restrictive creation mode nor a directory permission requirement. A disposable startup on macOS with umask `0022` created `wrapped.sqlite`, `wrapped.sqlite-wal`, and `wrapped.sqlite-shm` with mode `0644`. In a directory other local users can traverse, these modes expose stored listening history or recent writes independently of HTTP authorization. The temporary parent used for the check was private. [Storage configuration](internal/storage/sqlite.go#L13) · [Deployment settings](spec.md#deployment) · [SQLite WAL files](https://www.sqlite.org/wal.html)

**Mitigation.** Use a service-owned `0700` state directory and umask `0077`. Check existing database, sidecar, and backup permissions on upgrade. Verify new files with the actual deployment service account and umask.

### AUTH-5. Sign-in rate limits can affect unrelated clients

**Evidence and impact.** Wrapped does not propagate a trusted browser client identity in its upstream credential request. Navidrome v0.65.0 keys its Subsonic password throttle by observed client IP and lowercased username. When all requests appear to originate from one Wrapped host or intermediary, failures for a username can consume the allowance shared by legitimate sign-ins for that username. The preview has a per-client-IP edge limit, including a burst allowance. The application adds no local limiter, and the behavior of deployed proxies and upstream client-IP extraction was not tested. [Upstream request construction](internal/auth/navidrome.go#L48) · [Preview limits](preview/nginx.conf#L4) · [Navidrome v0.65.0 authentication middleware](https://github.com/navidrome/navidrome/blob/v0.65.0/server/subsonic/middlewares.go)

**Mitigation.** Coordinate edge and upstream rate limits for the real topology. Scope limits using verified client identity, bound aggregate login work, and verify that failures from one client leave another client's legitimate sign-in available. Trust client-IP metadata only from explicitly trusted hops. [OWASP login throttling](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html#login-throttling)

### AUTH-6. Ingest accepts operator-chosen tokens with no strength requirement

**Evidence and impact.** Startup accepts any nonempty single-line token. The handler compares its digest in constant time, and the credential authorizes writing snapshots for any submitted listener. In a deployment with a guessable or reused token and a reachable ingest endpoint, report integrity depends on guessing resistance the service does not enforce. The checked-in preview generates a strong random token. [Startup validation](cmd/navidrome-wrapped/main.go#L32) · [Bearer check](internal/ingest/http.go#L20) · [Listener selected by upload](internal/ingest/store.go#L60) · [Preview credential generation](preview/prepare.sh#L27)

**Mitigation.** Specify a cryptographically generated token with at least 32 random bytes, with a rotation procedure. Restrict ingest to the uploader where feasible. Treat token exposure as write access to every listener's snapshots.

## Additional hardening

- Keep both the browser-to-Wrapped and Wrapped-to-Navidrome credential paths within the intended trust boundary. The Subsonic token and salt are reusable upstream credentials if captured. A fresh salt on each request does not give a captured pair an expiry. The preview terminates upstream TLS at its proxy and relays to Navidrome over HTTP on the fixture bridge. Production deployments should protect any cross-host credential-bearing leg and exclude request bodies from logs and traces. [Wrapped token request](internal/auth/navidrome.go#L41) · [Preview upstream hop](preview/nginx.conf#L58) · [Navidrome v0.65.0 token validation](https://github.com/navidrome/navidrome/blob/v0.65.0/server/subsonic/middlewares.go)
- Set frame restrictions on sign-in and report HTML if embedding is unnecessary. The application and checked-in proxy set no `frame-ancestors` or `X-Frame-Options`. Same-origin form protection helps against direct cross-origin submissions, and `SameSite=Lax` limits cookies in cross-site frames. [Response headers](internal/reports/http.go#L36) · [Preview proxy](preview/nginx.conf) · [OWASP clickjacking defense](https://cheatsheetseries.owasp.org/cheatsheets/Clickjacking_Defense_Cheat_Sheet.html)
- Keep the preview proxy image patched. The pinned Nginx `1.28.3` is within vendor advisory version ranges. The checked-in configuration does not enable HTTP/2, HTTP/3, or the shared TLS session cache implicated in the authentication-adjacent advisories reviewed. Image contents and runtime directives were outside this check. [Image pin](preview/compose.yaml#L21) · [Nginx configuration](preview/nginx.conf) · [Nginx security advisories](https://nginx.org/en/security_advisories.html) · [CVE-2026-97629 configuration preconditions](https://security-tracker.debian.org/tracker/CVE-2026-97629)

## Controls verified

| Area | Evidence |
| --- | --- |
| Credential exchange | Tests cover verified TLS, a fresh salt in the form body, redirect refusal, timeout, and invalid or incomplete upstream responses. Failure responses carry no session cookie or upstream response body. [Login tests](internal/auth/http_test.go#L26) |
| Session cookie and lifecycle | Tests cover cookie flags, cross-origin rejection, logout revocation, exact expiry, cleanup, and concurrent access. Source uses a 32-byte cryptographic random token, a host-only `__Host-` cookie, and digest-only session keys. [Session tests](internal/auth/http_test.go#L136) · [Session source](internal/auth/sessions.go#L14) |
| Redirects and authorization | Tests cover same-origin bookmark redirects and owner-only report access. Every report handler carries authenticated identity through parameterized queries, including the cover membership check. Private reads and sign-in responses use `Cache-Control: private, no-store`. [Redirect tests](internal/auth/http_test.go#L136) · [Report tests](internal/reports/http_test.go#L28) · [Report SQL](internal/storage/queries/reports.sql#L1) |
| Ingest | Existing tests cover missing and wrong credentials, size bounds, stale uploads, and concurrent replacement. The bearer is checked before decoding and writing. [Ingest tests](internal/ingest/http_test.go#L76) · [Bearer check](internal/ingest/http.go#L19) |

## Validation and static-analysis triage

| Check | Result |
| --- | --- |
| `go test -count=1 -timeout=90s ./...` | Passed. |
| `go test -race -count=1 -timeout=90s ./internal/auth ./internal/reports ./internal/ingest ./cmd/navidrome-wrapped` | Passed. |
| `mise install --locked golangci-lint` and `mise exec -- golangci-lint run ./...` | Passed with temporary mise cache, data, and state directories. Golangci-lint `2.16.0`, zero issues. |
| `mise exec -- golangci-lint run --timeout=3m --enable=gosec ./internal/auth/... ./internal/reports/... ./internal/ingest/... ./cmd/navidrome-wrapped/...` | Ten diagnostics reviewed below. |
| `govulncheck -show verbose ./...` | Exit 0 on `darwin/arm64`. |
| `GOOS=linux GOARCH=amd64 govulncheck -show verbose ./cmd/navidrome-wrapped` | Exit 0. |
| `GOOS=wasip1 GOARCH=wasm govulncheck -show verbose ./navidrome-plugin` | Exit 0. |
| Disposable service startup with an empty state directory and umask `0022` | Database and both sidecars created as `0644`. No upstream login was attempted. |

All three dependency scans reported no vulnerabilities with `govulncheck v1.7.0`, Go `1.27.5`, and the Go vulnerability database revision `2026-12-11 21:51:05 UTC`. [Go vulnerability management](https://go.dev/doc/security/vuln/)

- `G304` is a false positive for request-driven file inclusion. The token file path is supplied through trusted process configuration. [Token loading](cmd/navidrome-wrapped/main.go#L32)
- `G710` is a false positive for an open redirect. `localReport` accepts a cleaned local path with the `/wrapped/` prefix and rejects URL forms that could leave the site. [Redirect validation](internal/auth/http.go#L114) · [Tests](internal/auth/http_test.go#L155)
- Two `G401` and two `G501` diagnostics identify MD5 in the Subsonic protocol and its test. Session and ingest token hashing use SHA-256. The upstream credential handling implications are recorded under Additional hardening. [Protocol computation](internal/auth/navidrome.go#L45) · [Session hashing](internal/auth/sessions.go#L56) · [Bearer hashing](internal/ingest/http.go#L20)
- `G404` and three `G115` diagnostics concern deterministic test image generation. The fixture uses no security-sensitive randomness and intentionally extracts pixels by byte. [Image test fixture](internal/ingest/cover_test.go#L24)
