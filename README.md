# Navidrome Wrapped

Yearly listening reports for Navidrome. See the [configuration reference](CONFIGURATION.md) for service and plugin settings and the [project specification](spec.md) for the report format.

## Demo

Open [demo/index.html](demo/index.html) in a browser from a local checkout, or download the file and open it directly. The gallery and cover art work offline. The listener, music, and artwork are fictional. Sign-in, year switching, and JSON and CSV downloads are unavailable in the demo. Copy PNG uses the browser clipboard where supported.

| Desktop recap | Mobile activity |
| --- | --- |
| ![Desktop demo recap with 1,284 plays, fictional album artwork, and a blue vinyl record](demo/desktop.png) | ![Mobile demo activity card showing monthly play counts and the August peak](demo/mobile.png) |

Regenerate the HTML after changing the gallery template or demo fixture.

```sh
UPDATE_PUBLIC_DEMO=1 go test -run '^TestPublicDemo$' ./internal/reports
```

## Quick start for an existing Navidrome server

Use Navidrome v0.65.0 and a separate HTTPS name for Wrapped, such as
`wrapped.example.com`. This guide uses Navidrome accounts for sign-in. Wrapped
must reach your existing Navidrome HTTPS base URL, including any base path, and
Navidrome must reach the Wrapped HTTPS endpoint. Both connections need trusted
TLS certificates. If you use SSO in front of Navidrome, make sure Wrapped can
reach an endpoint where Navidrome validates Subsonic credentials.
[Deployment settings](spec.md#deployment) · [Experimental Synology DSM setup](#synology-dsm-7)

### 1. Get the artifacts and start Wrapped

From the [releases page](https://github.com/ninedraft/navidrome-wrapped/releases),
download `navidrome-wrapped.ndp` and either the service archive for your OS and
architecture or the published container image for the same release. Compare
the downloads' SHA-256 hashes with the release checksum file. For the image,
use the release's [multi-platform digest](#production-container-image). If a
release is unavailable, [build from source](#build) or use the
[isolated preview](preview/README.md).

- **Docker Compose** — Follow the [Compose deployment](#docker-compose-deployment)
  to start the service and its HTTPS proxy. Use the deployment files from the
  same release tag.
- **Linux with systemd** — Follow the [systemd deployment](#linux-systemd-deployment)
  to run the binary as a dedicated service account.
- **Foreground binary** — Extract the archive into a new directory. In that
  directory, run the following as the unprivileged user that will run Wrapped.
  Replace the example URL with your Navidrome HTTPS base URL. Keep the token
  file private and reuse it across restarts.

  ```sh
  umask 077
  mkdir -p -m 700 state
  (set -C; openssl rand -hex 32 > state/ingest-token)
  WRAPPED_DB_PATH="$PWD/state/wrapped.sqlite" \
    WRAPPED_INGEST_TOKEN_FILE="$PWD/state/ingest-token" \
    WRAPPED_NAVIDROME_URL=https://navidrome.example.com \
    ./navidrome-wrapped
  ```

For a binary installation, use the [Nginx example](deploy/nginx.conf) in the
proxy's `http` context. Set `server_name` to your Wrapped hostname, remove
`default_server` from the `listen` directives when adding it to a shared
proxy, and point the TLS directives to your certificate chain and key.
It forwards to Wrapped on `127.0.0.1:8080`, preserves the public host,
strips client identity headers, rate-limits sign-in, and forwards the ingest
bearer token. Keep the backend port private. Run `nginx -t` before reloading
the proxy. Open
`https://wrapped.example.com/` and check that the sign-in form loads before
enabling the plugin. [Proxy settings](spec.md#deployment)

### 2. Install and configure the Navidrome plugin

1. On the existing Navidrome server, set `EnableScrobbleHistory = true`
   and `Plugins.Enabled = true` if needed. The equivalent environment
   variables are `ND_ENABLESCROBBLEHISTORY=true` and `ND_PLUGINS_ENABLED=true`.
   Restart Navidrome if you changed its settings. Wrapped can only count
   history that Navidrome recorded.
2. Copy `navidrome-wrapped.ndp` into Navidrome's `Plugins.Folder` (by default
   `plugins` under `DataFolder`) and give the Navidrome process read access.
   If Navidrome runs in a container, copy it into the mounted plugin folder.
   The standard package can reach public addresses. If the Wrapped hostname
   resolves to a private address from Navidrome, build the plugin with the
   [hostname and private IP or CIDR grant](CONFIGURATION.md#private-ingest-endpoint-grants) before copying it.
3. As a Navidrome admin, open **Plugins**, click **Rescan**, and open the
   settings for **Navidrome Wrapped**. Set **HTTPS ingest URL** to
   `https://wrapped.example.com/api/v1/reports` and **Ingest token** to the
   contents of the token file created for the service. Set **Report timezone**
   to an IANA name such as `Europe/Nicosia`, or leave it at `UTC`. Leave
   **On-load backfill year** blank for the current year, or enter a past year
   to verify with history you already have.
4. Assign the opted-in listener accounts and grant access to the libraries
   whose tracks should appear in their reports. Each listener also needs
   access to those libraries in Navidrome. Save the settings and enable the
   plugin. [Navidrome plugin setup](https://www.navidrome.org/docs/usage/features/plugins/)

### 3. Verify the first report

Check the Navidrome log for `Wrapped refresh queued` after enabling. It shows
the trigger, report year, queue counts and elapsed time. The plugin processes
jobs one at a time. Failed collection or upload logs include the failed
operation and elapsed time. At debug level, `Wrapped refresh upload accepted`
confirms that the service acknowledged the upload.

The Wrapped service logs `report ingest accepted` with `outcome=committed`
for a saved snapshot and `outcome=unchanged` for an equal or older upload.
Both return HTTP `204`. Rejections report the stage and HTTP status.
Storage failures include a numeric SQLite result code when available.

Open `https://wrapped.example.com/` and sign in as an assigned listener
using their Navidrome credentials. Check the report year and a known play
recorded from January 1 through November 30 in the report timezone. A saved
report can show zero plays if there is no history in that window. If the page
says **No report available yet**, check that the listener was assigned and
look for refresh or upload errors in the Navidrome log. The plugin refreshes
again nightly at 04:00 Navidrome server time. If you ran a one-time backfill,
clear **On-load backfill year** after verifying it.
See the [troubleshooting guide](TROUBLESHOOTING.md) for install, refresh, and
storage failures.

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

## Deployment

See [Back up, upgrade, and restore Wrapped](BACKUP_RESTORE.md) for SQLite
snapshots, service and plugin replacement, and rollback into fresh private
state.

### Production container image

For a published release, find the multi-platform digest in the release workflow's
`publish-image` job summary or use `docker buildx imagetools inspect` on the version tag.
Use the top-level digest, which lets Docker select the image for its host architecture.

```sh
docker buildx imagetools inspect ghcr.io/ninedraft/navidrome-wrapped:v0.1.0
WRAPPED_IMAGE="ghcr.io/ninedraft/navidrome-wrapped@${WRAPPED_DIGEST:?set WRAPPED_DIGEST to the sha256 digest}"
docker pull "$WRAPPED_IMAGE"
```

For a local build, build and load the image from the repository root. Use
`linux/amd64` or `linux/arm64` for `--platform`.

```sh
docker buildx build --platform linux/arm64 --load -t navidrome-wrapped:local .
```

To export both architectures together, set `BUILDX_BUILDER` to the name of a
Buildx builder with the `docker-container` driver. See the
[Docker multi-platform build guide](https://docs.docker.com/build/building/multi-platform/).

```sh
mkdir -p dist
docker buildx build --builder "${BUILDX_BUILDER:?set BUILDX_BUILDER}" --platform linux/amd64,linux/arm64 \
  --output type=oci,dest=dist/navidrome-wrapped.oci.tar .
```

Set `TOKEN_FILE` to the absolute path of your ingest token file. Make it readable
by container UID/GID `10001:10001` and restrict access to that account. The named
volume keeps SQLite data across container replacements. Docker initializes a new
volume from the image's private `/state` directory. For an existing volume or
bind mount, `/state` must be owned by `10001:10001` with mode `0700`. Follow the
[state file requirements](spec.md#deployment) for any existing SQLite files.
If you move state to a different mount, set both `WRAPPED_DB_PATH` and
`SQLITE_TMPDIR` to use that mount.

```sh
docker run -d --name navidrome-wrapped \
  --publish 127.0.0.1:8080:8080 \
  --mount type=volume,source=wrapped-state,target=/state \
  --mount "type=bind,source=${TOKEN_FILE:?set TOKEN_FILE},target=/run/secrets/ingest-token,readonly" \
  --env WRAPPED_NAVIDROME_URL=https://navidrome.example.com \
  "${WRAPPED_IMAGE:-navidrome-wrapped:local}"
```

Point the trusted HTTPS reverse proxy at `127.0.0.1:8080` and follow the
[proxy settings](spec.md#deployment). The image includes public root CAs. If
Navidrome uses a private CA, mount a readable PEM bundle and set `SSL_CERT_FILE`
to its path inside the container.

### Docker Compose deployment

Copy [compose.yaml](deploy/compose.yaml), [nginx.conf](deploy/nginx.conf), and
[.env.example](deploy/.env.example) into a dedicated directory on a Docker host
with port 443 available. This stack connects to your existing Navidrome v0.65.0
server over HTTPS. Only Nginx publishes a port. Wrapped listens on loopback in
Nginx's network namespace and stores SQLite in the `wrapped-state` volume.

1. Copy `.env.example` to `.env`. Set `WRAPPED_IMAGE` to the release image
   pinned by digest and `WRAPPED_NAVIDROME_URL` to the existing Navidrome
   HTTPS base URL, including any base path. The endpoint must be reachable
   from the container, present a trusted certificate, and let Navidrome
   validate Subsonic credentials without an injected SSO identity.
2. Point a DNS name such as `wrapped.example.com` at the Docker host. Create
   the TLS directory with `(umask 077; mkdir -p private/tls)`. Put
   its certificate chain and key in `private/tls/fullchain.pem` and
   `private/tls/privkey.pem`. Keep the key readable only by the operator
   and Nginx's master process. Arrange certificate renewal and run
   `docker compose exec proxy nginx -s reload` after updating the files.
3. Generate the ingest token on the Docker host. The command refuses to
   overwrite an existing token. On standard rootful Linux,
   the file-backed secret keeps its host ownership and permissions. If
   Docker maps user IDs, use the host IDs that map to container
   UID/GID `10001:10001`.

   ```sh
   umask 077
   chmod 600 private/tls/privkey.pem
   (set -C; openssl rand -hex 32 > private/ingest-token)
   sudo chown 10001:10001 private/ingest-token
   docker compose config --quiet
   docker compose pull
   docker compose up -d
   ```


Continue with [plugin setup](#2-install-and-configure-the-navidrome-plugin)
using `private/ingest-token` as the token file.

Nginx accepts HTTPS ingest on the same origin and forwards the bearer token for
validation. It strips incoming identity headers and rate-limits sign-in POSTs
by the direct connection address. Keep the token and TLS key out of `.env` and
version control. [Proxy settings](spec.md#deployment) · [Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/) · [Nginx advisories](https://nginx.org/en/security_advisories.html)

Run `docker compose down` to stop the stack while retaining saved reports.
The `--volumes` option deletes the SQLite volume.

### Linux systemd deployment

Use the [example unit](deploy/systemd/navidrome-wrapped.service) on a Linux host
with systemd 251 or newer. From the repository root, put the service binary for
your Linux architecture at `dist/navidrome-wrapped`. Extract it from the
release archive or run `make build-service` on Linux. The commands use
`useradd` from shadow-utils and assume `/usr/sbin/nologin` is available.
If this installation already has a dedicated `navidrome-wrapped` user and
group, reuse them.

```sh
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin navidrome-wrapped
sudo install -o root -g root -m 0755 dist/navidrome-wrapped /usr/local/bin/navidrome-wrapped
sudo install -o root -g root -m 0644 deploy/systemd/navidrome-wrapped.service /etc/systemd/system/
sudo install -d -o root -g root -m 0700 /etc/navidrome-wrapped
sudo sh -c 'umask 077; set -C; openssl rand -hex 32 > /etc/navidrome-wrapped/ingest-token'
sudoedit /etc/navidrome-wrapped/service.env
```

In `service.env`, set the HTTPS base URL of your existing Navidrome server,
including its base path if configured. The Wrapped host must trust its TLS
certificate. For a private CA, add it to the Linux system trust store.

```ini
WRAPPED_NAVIDROME_URL=https://navidrome.example.com
```

Configure the HTTPS reverse proxy on the same host to forward to
`127.0.0.1:8080` using the [proxy settings](spec.md#deployment). Then verify
and start the unit.

```sh
sudo systemd-analyze verify /etc/systemd/system/navidrome-wrapped.service
sudo systemctl daemon-reload
sudo systemctl enable --now navidrome-wrapped.service
sudo journalctl -u navidrome-wrapped.service -b
```

Continue with [plugin setup](#2-install-and-configure-the-navidrome-plugin)
using `/etc/navidrome-wrapped/ingest-token` as the token file.
systemd supplies Wrapped with a private read-only copy of the token.
It creates `/var/lib/navidrome-wrapped` with mode `0700` for the database
and its SQLite sidecar files. `systemctl stop` retains that directory and
`systemctl restart` reloads the token and configuration.
[systemd execution settings](https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html)

## CI and releases

For the first public preview, record deployment verification and maintainer risk acceptance in the [release security checklist](RELEASE_SECURITY_CHECKLIST.md).

GitHub Actions builds the artifacts, uploads the Go coverage profile as `go-coverage`, and runs race tests and lint on pull requests and branch or tag pushes. Pushing a version tag such as `v0.1.0` publishes service archives for Linux and macOS on amd64 and arm64, the installable `.ndp` plugin, both DSM SPKs, and SHA-256 checksums after CI passes.

After GoReleaser succeeds, the workflow publishes one GHCR image tag matching the
Git tag for Linux amd64 and arm64. The publishing job refuses to overwrite an
existing tag. On the first public release, set the package visibility to Public
in GitHub and verify an anonymous pull by digest.
[GitHub Container registry documentation](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)

Rehearse a release locally with Go, Make, and mise installed.

```sh
mise install --locked
mise exec -- goreleaser check
mise exec -- goreleaser release --snapshot --clean
unzip -Z1 dist/navidrome-wrapped.ndp
```

The snapshot writes service archives and checksums to `dist/goreleaser/`, the standard plugin to `dist/navidrome-wrapped.ndp`, and the SPKs to `dist/synology/`.

Run `navidrome-wrapped --version` to print the build version and source commit without loading service configuration. GoReleaser builds report the release or snapshot version and commit. A local `make build-service` reports `dev` and uses the checkout commit when Go embeds it, or `unknown` when it is unavailable.

Before tagging a release, set the plugin manifest version to the tag's version without the leading `v`. Both plugin builds use that manifest version. For example, tag `v0.1.0` pairs service and plugin version `0.1.0` with DSM package version `0.1.0-<commit-count>`. The service inside the SPK reports the full build version and commit. During a snapshot build, DSM uses the numeric version and commit count in its package metadata, while the plugin still uses its checked-in manifest version.

## Synology DSM 7

The experimental SPKs are built for DSM 7.0-41890 or later on x86-64 and 64-bit ARM. Installation requires a native DSM package named `navidrome` at v0.65.0 or later. As of December 12, 2026, SynoCommunity publishes v0.64.2-12, so its current package does not satisfy the dependency. Package Center installation and upgrade still need verification on a NAS or Virtual DSM with a compatible Navidrome package. [SynoCommunity package listing](https://synocommunity.com/package/navidrome) · [DSM package architectures](https://help.synology.com/developer-guide/appendix/platarchs.html)

1. In DSM Package Center, manually install the Wrapped SPK for your NAS architecture and start it. The package creates its bearer token under `/var/packages/navidrome-wrapped/var/private/ingest-token` on first start. The default ingest endpoint is `http://127.0.0.1:18080/api/v1/reports`. If that port is in use, write an available port into the package's `private/ingest-port` file and restart Wrapped. Both packages must share the NAS network namespace.
2. Extract `navidrome-wrapped.ndp` from the SPK's `package.tgz` and copy it to the configured `Plugins.Folder` with the Navidrome account's read access. Check `/var/packages/navidrome/var/navidrome.toml` for `DataFolder` and the plugin folder. The default is `plugins` under `DataFolder`. Enable plugins and scrobble history. Rescan in Navidrome's Plugins UI, set **Ingest URL** to the local endpoint, and enter the token in the plugin settings. Grant the plugin the appropriate listeners and libraries, then enable it. Navidrome schedules an on-load refresh and the nightly run. Keep the filename and existing grants when replacing a previously installed Wrapped plugin. [SynoCommunity Navidrome paths](https://docs.synocommunity.com/packages/navidrome/#data-locations) · [Navidrome plugins](https://www.navidrome.org/docs/usage/features/plugins/)
3. Configure an authenticating HTTPS reverse proxy with Unix socket support on the NAS. Give only its trusted worker account access to the package group for `/var/packages/navidrome-wrapped/var/run/http.sock`. The proxy must authenticate users and overwrite `Remote-User` with the exact Navidrome username. DSM sign-in alone establishes a DSM identity. An explicit mapping or a proxy account with the matching Navidrome username is required. The preview has a working Nginx example. Keep the ingest route off the public virtual host. [Preview Nginx configuration](preview/nginx.synology.conf) · [DSM Web Station Unix proxy targets](https://help.synology.com/developer-guide/resource_acquisition/web_service.html#reverse_proxy-service)
4. On upgrades, use Package Center to stop the old service and install the new SPK. The package keeps SQLite data, the token, and the port setting in its private state directory and saves one pre-upgrade backup as `private/preupgrade.tgz` before migrating. Save a separate copy of the stopped package's private state before uninstalling or moving volumes. The uninstall scripts leave Navidrome and Wrapped state alone. Remove the Wrapped plugin or its grants separately if you want to stop further refresh attempts. [DSM package data directories](https://help.synology.com/developer-guide/integrate_dsm/fhs.html)

The [preview](preview/README.md#synology-loopback-preview) exercises the socket and loopback paths with the pinned Navidrome v0.65.0 image.

## Local preview

Run the [isolated Navidrome v0.65.0 preview](preview/README.md) to generate fixture reports and verify both sign-in modes and ingest limits.

## Sign in

Open `/` to sign in with Navidrome and view your latest report. Set `WRAPPED_NAVIDROME_URL` to Navidrome's HTTPS base URL. For an existing authenticating proxy, set `WRAPPED_AUTH_MODE=proxy` on upgrade and keep the same SQLite file. See the [deployment settings](spec.md#deployment) for proxy headers and rate limits.

## Rotate the ingest token

1. Disable Wrapped in Navidrome's Plugins UI to pause collection. Keep the
   plugin installed with the same listener and library assignments. Let any
   upload already in flight finish before replacing the credential.
2. From a private shell with tracing disabled, run the following as the owner
   of the token file. Set `WRAPPED_INGEST_TOKEN_FILE` to its path on the host.
   For the systemd example, run as root and use
   `/etc/navidrome-wrapped/ingest-token`. For DSM, use
   `/var/packages/navidrome-wrapped/var/private/ingest-token`. For a file mounted
   into a container, use the host source path and preserve the ownership needed
   by the service to read the replacement file.

   ```sh
   (
       set -eu
       set +x
       umask 077
       token_file=${WRAPPED_INGEST_TOKEN_FILE:?set the host token file path}
       temporary=$(mktemp "${token_file}.XXXXXX")
       trap 'rm -f "$temporary"' EXIT
       openssl rand -hex 32 > "$temporary"
       mv -f "$temporary" "$token_file"
   )
   ```

3. Restart Wrapped against the same SQLite state. On systemd, run
   `sudo systemctl restart navidrome-wrapped.service`. On DSM, stop and start the
   package in Package Center. With Docker Compose and a file-backed secret,
   recreate the Wrapped container so it mounts the replacement file. In the
   local preview, run
   `docker compose -f preview/compose.yaml up -d --force-recreate --no-deps wrapped`
   with the same project and fixture settings. Navidrome-mode listeners will
   need to sign in again.
   [Compose file-backed secrets](https://docs.docker.com/compose/how-tos/use-secrets/)
4. Open the private token file through a trusted channel and paste its value into
   **Ingest Token** in Navidrome's Wrapped plugin settings. Save the settings
   while the plugin is disabled, then enable it. Keep the token out of command
   arguments, shell history, and logs.
5. Confirm that a saved report is still available and that the on-load refresh
   uploads successfully. The [local preview smoke test](preview/README.md)
   checks that the old bearer returns HTTP 401, the replacement accepts a
   replay with HTTP 204, and the saved snapshots match before collection resumes.

## Offline listener maintenance

Navidrome usernames are mutable. A new account that reuses a username can inherit the old account's report access unless you detach the old mapping first.

Removing the plugin assignment opts the listener out of future refreshes. Saved reports stay available to the account until you detach the listener or delete the reports. In Navidrome sign-in mode, Wrapped sessions expire one hour after sign-in. An upstream password change, sign-out, or account deletion leaves existing Wrapped cookies valid until they expire. Stop every Wrapped instance to invalidate all local sessions. In proxy mode, revoke the departing account's access and sessions at the authenticating proxy before allowing the username to be reused.

### Offboard an account

1. Reserve the username during maintenance. In Navidrome's Plugins UI, remove the departing account from Wrapped's user assignment. If **All users** is enabled, switch to explicit assignments that exclude the account. Leave the plugin enabled for remaining assigned listeners while its queue drains.
2. Verify that pending and running refreshes have drained. On Navidrome v0.65.0, run this from the Navidrome host or container as a user with read access to its plugin data, replacing `NAVIDROME_DATA_FOLDER` with the actual data path. Wait for a successful result of zero. Pending jobs persist across restarts. If the plugin was disabled when the last assignment was removed and work remains, keep the username reserved until the queue can drain with the departing account excluded. [Navidrome v0.65.0 queue storage](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/host_taskqueue.go)

   ```sh
   sqlite3 -readonly "NAVIDROME_DATA_FOLDER/plugins/navidrome-wrapped/taskqueue.db" \
     "SELECT count(*) FROM tasks WHERE queue_name = 'refresh' AND status IN ('pending', 'running');"
   ```

3. Stop Wrapped and revoke the departing account's sign-in at the identity source. Run the following commands as the Wrapped service user, with `WRAPPED_DB_PATH` set to the existing, migrated database. Use the departing listener's UUID from the first `list`. Detaching frees the username and retains the old reports in SQLite. Verify the row now shows `(detached)` and the username is absent from the list.

   ```sh
   navidrome-wrapped listeners --offline list
   navidrome-wrapped listeners --offline detach UUID
   navidrome-wrapped listeners --offline list
   ```

4. Restart Wrapped before releasing the username. A new account that reuses it starts with no reports. Assign the replacement account to the plugin only if it opts in. Its first upload creates a new UUID.

For a rename within the same account, drain the queue and stop Wrapped before using `navidrome-wrapped listeners --offline rename UUID NEW_USERNAME`. Verify the mapping with `list` before restarting. The existing UUID, report URLs, and snapshots follow the account to the new username.

### Delete saved reports

To delete saved reports, remove the plugin assignment, verify that refresh jobs have drained, and stop Wrapped as above. You can delete reports for a detached UUID during offboarding. Preview the affected years before confirming deletion.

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
