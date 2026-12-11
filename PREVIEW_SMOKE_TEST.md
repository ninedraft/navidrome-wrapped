# Navidrome v0.65.0 preview smoke test

## Setup verified on 2026-12-11

The isolated OrbStack preview runs Navidrome v0.65.0 (`b2debbb3`), Nginx
1.28.3, and the Wrapped service. This workspace keeps the local Compose
configuration and fixture credentials under the Git-ignored `dist/preview/`.
Navidrome is available at `http://127.0.0.1:14533`. The Wrapped proxy uses
`https://wrapped-preview.test:18443` with the preview CA in
`dist/preview/ca.crt`. Host-side curl requests can use
`--resolve wrapped-preview.test:18443:127.0.0.1` and `--cacert dist/preview/ca.crt`.

Both listeners can read library 1, which contains two generated tracks and
album artwork. These counts come from Navidrome's scrobble history after a
restart. The plays were submitted through the Subsonic scrobble endpoint.

| Listener | 2025 | 2026 |
| --- | ---: | ---: |
| `listener-a` | 1 | 2 |
| `listener-b` | 0 | 1 |

The installed plugin has read access to library 1. Its local manifest allows
the proxy hostname and its private IP. The configured HTTPS ingest URL ends
in `/api/v1/reports`, and the configured token matches the service token file.
The migrated Wrapped database passed SQLite's quick check and had zero report
rows. The plugin is disabled pending the on-load collection check.

| Proxy check | Observed result |
| --- | --- |
| Read with a supplied `Remote-User` and no credentials | HTTP 401 |
| Authenticated read for a missing report | HTTP 404 from Wrapped |
| Ingest without a bearer token | HTTP 401 |
| Invalid report sent from the Navidrome container with the correct bearer and trusted TLS | HTTP 400 from Wrapped |
| Invalid report body of 8 MiB | HTTP 400 from Wrapped |
| Body of 8 MiB plus one byte | HTTP 413 |
| Direct connection to the Wrapped backend from Navidrome | Connection refused |

The running Nginx configuration supplies the authenticated username as
`Remote-User` on reads. On ingest, it clears that header and forwards
`Authorization`. Wrapped listens on loopback in the proxy's network namespace.

`make build-plugin build-service`, `go test ./...`, and the pinned
`golangci-lint` check passed.
