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
| `make build-spk` | DSM 7 packages for amd64 and arm64 in `dist/synology/`, including the local ingest plugin |
| `make check-spk` | Builds and checks both SPKs and both plugin manifests |

SPK builds also need jq.

## CI and releases

For the first public preview, record deployment verification and maintainer risk acceptance in the [release security checklist](RELEASE_SECURITY_CHECKLIST.md).

GitHub Actions builds the artifacts, uploads the Go coverage profile as `go-coverage`, and runs race tests and lint on pull requests and branch or tag pushes. Pushing a version tag such as `v0.1.0` publishes service archives for Linux and macOS on amd64 and arm64, the installable `.ndp` plugin, both DSM SPKs, and SHA-256 checksums after CI passes.

Rehearse a release locally with Go, Make, and mise installed.

```sh
mise install --locked
mise exec -- goreleaser check
mise exec -- goreleaser release --snapshot --clean
unzip -Z1 dist/navidrome-wrapped.ndp
```

The snapshot writes service archives and checksums to `dist/goreleaser/`, the standard plugin to `dist/navidrome-wrapped.ndp`, and the SPKs to `dist/synology/`.

## Synology DSM 7

The SPKs are built for DSM 7.0-41890 or later on x86-64 and 64-bit ARM. Installation requires a native DSM package named `navidrome` at v0.65.0 or later. As of December 12, 2026, SynoCommunity publishes v0.64.2-12, so its current package does not satisfy the dependency. Package Center installation and upgrade still need verification on a NAS or Virtual DSM with a compatible Navidrome package. [SynoCommunity package listing](https://synocommunity.com/package/navidrome) · [DSM package architectures](https://help.synology.com/developer-guide/appendix/platarchs.html)

1. In DSM Package Center, manually install the Wrapped SPK for your NAS architecture and start it. The package creates its bearer token under `/var/packages/navidrome-wrapped/var/private/ingest-token` on first start. The default ingest endpoint is `http://127.0.0.1:18080/api/v1/reports`. If that port is in use, write an available port into the package's `private/ingest-port` file and restart Wrapped. Both packages must share the NAS network namespace.
2. Extract `navidrome-wrapped.ndp` from the SPK's `package.tgz` and copy it to the configured `Plugins.Folder` with the Navidrome account's read access. Check `/var/packages/navidrome/var/navidrome.toml` for `DataFolder` and the plugin folder. The default is `plugins` under `DataFolder`. Enable plugins and scrobble history. Rescan in Navidrome's Plugins UI, set **Ingest URL** to the local endpoint, and enter the token in the plugin settings. Grant the plugin the appropriate listeners and libraries, then enable it. Navidrome schedules an on-load refresh and the nightly run. Keep the filename and existing grants when replacing a previously installed Wrapped plugin. [SynoCommunity Navidrome paths](https://docs.synocommunity.com/packages/navidrome/#data-locations) · [Navidrome plugins](https://www.navidrome.org/docs/usage/features/plugins/)
3. Configure an authenticating HTTPS reverse proxy with Unix socket support on the NAS. Give only its trusted worker account access to the package group for `/var/packages/navidrome-wrapped/var/run/http.sock`. The proxy must authenticate users and overwrite `Remote-User` with the exact Navidrome username. DSM sign-in alone establishes a DSM identity. An explicit mapping or a proxy account with the matching Navidrome username is required. The preview has a working Nginx example. Keep the ingest route off the public virtual host. [Preview Nginx configuration](preview/nginx.synology.conf) · [DSM Web Station Unix proxy targets](https://help.synology.com/developer-guide/resource_acquisition/web_service.html#reverse_proxy-service)
4. On upgrades, use Package Center to stop the old service and install the new SPK. The package keeps SQLite data, the token, and the port setting in its private state directory and saves one pre-upgrade backup as `private/preupgrade.tgz` before migrating. Save a separate copy of the stopped package's private state before uninstalling or moving volumes. The uninstall scripts leave Navidrome and Wrapped state alone. Remove the Wrapped plugin or its grants separately if you want to stop further refresh attempts. [DSM package data directories](https://help.synology.com/developer-guide/integrate_dsm/fhs.html)

The [preview](preview/README.md#synology-loopback-preview) exercises the socket and loopback paths with the pinned Navidrome v0.65.0 image.

## Local preview

Run the [isolated Navidrome v0.65.0 preview](preview/README.md) to generate fixture reports and verify both sign-in modes and ingest limits.

## Sign in

Open `/` to sign in with Navidrome and view your latest report. Set `WRAPPED_NAVIDROME_URL` to Navidrome's HTTPS base URL. For an existing authenticating proxy, set `WRAPPED_AUTH_MODE=proxy` on upgrade and keep the same SQLite file. See the [deployment settings](spec.md#deployment) for proxy headers and rate limits.

## Offline listener maintenance

Navidrome usernames are mutable. A new account that reuses a username can inherit the old account's report access unless you detach the old mapping first.

Before changing or reusing a username, pause plugin refreshes for the affected account and let queued jobs finish. Stop the Wrapped service to end active sessions and prevent ingest during maintenance. Run the following commands as the service user, with `WRAPPED_DB_PATH` set to the existing, migrated database.

```sh
navidrome-wrapped listeners --offline list
navidrome-wrapped listeners --offline rename UUID NEW_USERNAME
navidrome-wrapped listeners --offline detach UUID
```

Use the UUID shown by `list`. For the same account, use `rename` to keep its report URLs and saved reports under the new username. For account removal or username reuse, use `detach` to revoke access to the old reports while retaining them in SQLite. The next upload for the freed name creates a new UUID. Run `list` again to verify the mapping before restarting Wrapped and resuming collection for the intended account.

To delete saved reports, pause plugin refreshes for the listener, drain or cancel queued jobs, and stop Wrapped. Preview the affected years before confirming deletion.

```sh
navidrome-wrapped listeners --offline delete-reports UUID 2025 --dry-run
navidrome-wrapped listeners --offline delete-reports UUID 2025 --confirm
```

Replace the year with `all` in both commands to delete every saved report for that UUID. Repeat the dry run to verify deletion before restarting Wrapped. Keep the listener unassigned from the plugin to prevent later refreshes from recreating deleted reports. Deleted rows can leave traces in SQLite files. Manage existing backups separately, since restoring an older backup can restore the deleted reports.

## Generate database code

Install the pinned sqlc version with `mise install --locked`. The lockfile covers Linux and macOS on x64 and arm64.

Edit the annotated SQL under `internal/storage/queries/` and run `mise exec -- sqlc generate`. sqlc reads the SQLite schema from `internal/migrator/migrations/` and writes Go code to `internal/storage/db/`.

After applying migrations, use `db.Prepare` to prepare the report queries. Pass the authenticated Navidrome username to each read and use `WithTx` to fetch the report, months, and rankings in one read transaction.

## License

Navidrome Wrapped is licensed under the [Apache License 2.0](LICENSE).
