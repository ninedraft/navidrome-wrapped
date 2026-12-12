# Navidrome Wrapped

Yearly listening reports for Navidrome. See the [project specification](spec.md) for the report format and deployment settings.

## Supported Navidrome versions

| Version tested | Status |
| --- | --- |
| **v0.65.0** | **Supported for production.** |
| v0.64.0, v0.64.1, v0.64.2 | Passed the Docker smoke tests. These releases predate the v0.65.0 security fixes. |
| v0.63.2, v0.62.0 | Incompatible. Required plugin host APIs are missing. |

See the [compatibility matrix](NAVIDROME_COMPATIBILITY.md) for test results and
upstream security fixes.

## Build

With Go 1.27.5 and Make installed, run these from the repository root.

| Command | Output |
| --- | --- |
| `make build-plugin` | Installable plugin at `dist/navidrome-wrapped.ndp` with `LICENSE` inside |
| `make build-service` | Service binary at `dist/navidrome-wrapped` with `dist/LICENSE` to distribute alongside it |

## CI and releases

GitHub Actions builds both artifacts, uploads the Go coverage profile as `go-coverage`, and runs race tests and lint on pull requests and branch or tag pushes. Pushing a version tag such as `v0.1.0` publishes service archives for Linux and macOS on amd64 and arm64, the installable `.ndp` plugin, and SHA-256 checksums after CI passes.

Rehearse a release locally with Go, Make, and mise installed.

```sh
mise install --locked
mise exec -- goreleaser check
mise exec -- goreleaser release --snapshot --clean
unzip -Z1 dist/navidrome-wrapped.ndp
```

The snapshot writes service archives and checksums to `dist/goreleaser/` and the plugin to `dist/navidrome-wrapped.ndp`.

## Local preview

Run the [isolated Navidrome v0.65.0 preview](preview/README.md) to generate fixture reports and verify both sign-in modes and ingest limits.

## Sign in

Open `/` to sign in with Navidrome and view your latest report. Set `WRAPPED_NAVIDROME_URL` to Navidrome's HTTPS base URL. For an existing authenticating proxy, set `WRAPPED_AUTH_MODE=proxy` on upgrade and keep the same SQLite file. See the [deployment settings](spec.md#deployment) for proxy headers and rate limits.

## Generate database code

Install the pinned sqlc version with `mise install --locked`. The lockfile covers Linux and macOS on x64 and arm64.

Edit the annotated SQL under `internal/storage/queries/` and run `mise exec -- sqlc generate`. sqlc reads the SQLite schema from `internal/migrator/migrations/` and writes Go code to `internal/storage/db/`.

After applying migrations, use `db.Prepare` to prepare the report queries. Pass the authenticated Navidrome username to each read and use `WithTx` to fetch the report, months, and rankings in one read transaction.

## License

Navidrome Wrapped is licensed under the [Apache License 2.0](LICENSE).
