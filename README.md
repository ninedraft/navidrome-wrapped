# Navidrome Wrapped

Yearly listening reports for Navidrome v0.65.0. See the [project specification](spec.md) for the report format and deployment settings.

## Build

With Go 1.27.5 and Make installed, run these from the repository root.

| Command | Output |
| --- | --- |
| `make build-plugin` | Installable plugin at `dist/navidrome-wrapped.ndp` with `LICENSE` inside |
| `make build-service` | Service binary at `dist/navidrome-wrapped` with `dist/LICENSE` to distribute alongside it |

## Local preview

Run the [isolated Navidrome v0.65.0 preview](preview/README.md) to generate fixture reports and verify proxy access and ingest limits.

## Generate database code

Install the pinned sqlc version with `mise install --locked`. The lockfile covers Linux and macOS on x64 and arm64.

Edit the annotated SQL under `internal/storage/queries/` and run `mise exec -- sqlc generate`. sqlc reads the SQLite schema from `internal/migrator/migrations/` and writes Go code to `internal/storage/db/`.

After applying migrations, use `db.Prepare` to prepare the report queries. Pass the authenticated Navidrome username to each read and use `WithTx` to fetch the report, months, and rankings in one read transaction.

## License

Navidrome Wrapped is licensed under the [Apache License 2.0](LICENSE).
