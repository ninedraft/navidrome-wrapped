# Navidrome v0.65.0 local preview

From a clean checkout, run these commands from the repository root. You need Docker Compose with Linux containers, Go 1.27.5, Make, OpenSSL, FFmpeg, `htpasswd`, `unzip`, `jq`, `curl`, and `sqlite3`.

```sh
./preview/prepare.sh
docker compose -f preview/compose.yaml up -d
./preview/smoke.sh
```

`prepare.sh` runs `make build-plugin build-service` and creates the Linux
service binary, a preview-only plugin package, synthetic tracks, passwords, a
bearer token, and 30-day TLS certificates under Git-ignored `dist/preview-repro/`.
The smoke script initializes a fresh Navidrome database and submits two plays for
`listener-a` and one for `listener-b` in each of 2024 and 2025. It enables the
plugin to backfill both years and signs in as each listener through Navidrome and
through the proxy using the same Wrapped SQLite file. It checks the newest
gallery, switching years, the empty state for a third listener, and access to
each listener's cards, exports, and covers. It also checks bookmark return,
invalid credentials, an upstream outage, logout, cross-origin submissions,
forged headers, sign-in rate limiting, session invalidation on restart, bearer
authentication, the 8 MiB limit, and backend isolation.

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
Navidrome volume and generated files preserve the fixture state between starts.
Run the smoke script once per fresh database because it creates the initial
admin and submits the fixture plays.

The smoke script restores Navidrome mode at the end. In that mode, Wrapped
verifies credentials through an internal HTTPS listener using the preview CA.
The preview uses Basic authentication in proxy mode for the synthetic listeners.
Wrapped shares the proxy's network namespace and binds to loopback. See the
[deployment contract](../spec.md#deployment) and the
[original smoke record](../PREVIEW_SMOKE_TEST.md).
