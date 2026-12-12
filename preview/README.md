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
The smoke script initializes a fresh Navidrome database, submits two plays for
`listener-a` and one for `listener-b`, and enables the plugin to backfill 2025.
It checks both listeners' HTML, JSON, CSV, CSV ZIP, and cover access with their own
credentials, with each other's credentials, and without credentials. It also
tests the downloaded archives with `unzip` and checks bearer authentication,
the 8 MiB boundary, and backend isolation.

Navidrome is at `http://127.0.0.1:14533`. The Wrapped proxy is at
`https://wrapped-preview.test:18443`. Use curl with
`--resolve wrapped-preview.test:18443:127.0.0.1` and
`--cacert dist/preview-repro/ca.crt`. If either host port is busy, export
`PREVIEW_NAVIDROME_PORT` or `PREVIEW_HTTPS_PORT` before starting Compose and
running the smoke script. The internal ingest URL always uses port 18443.
The preview uses Docker subnet `172.30.66.0/29`.

Stop the preview with `docker compose -f preview/compose.yaml down`. The
Navidrome volume and generated files preserve the fixture state between starts.
Run the smoke script once per fresh database because it creates the initial
admin and submits the fixture plays.

The proxy uses Basic authentication for these synthetic listeners. Wrapped
shares the proxy's network namespace and binds to loopback. Before enabling
access in another deployment, repeat the identity and network checks from
[WR-1](../SECURITY_REVIEW_preview.md#wr-1-report-identity-depends-on-proxy-isolation).
See the [deployment contract](../spec.md#deployment) and the
[original smoke record](../PREVIEW_SMOKE_TEST.md).
