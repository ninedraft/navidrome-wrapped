# Navidrome Wrapped

Yearly listening reports for Navidrome v0.65.0. A Go WASM plugin builds reports. A small Go web service serves private HTML pages and downloads in JSON, CSV, and CSV ZIP formats.

## Collection

- The admin records opt-in through Navidrome's per-user plugin assignments. Read each assigned listener's history with `ScrobbleRetriever`. Navidrome must have scrobble history enabled. History can predate the plugin and can be incomplete. [Navidrome Users API](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#users)
- Count plays from January 1 at midnight through an exclusive end. Use the earlier of December 1 at midnight and collection start rounded down to a whole second. Use the report timezone for calendar boundaries and convert the exclusive end to the retriever's inclusive Unix-second bound.
- Resolve distinct media file IDs in batches of up to 100 with `Matcher`, scoped to the listener. Grant the plugin access to the libraries whose track metadata it should use. A successful lookup with no matching track counts as unresolved. Publish after all history pages and metadata lookups succeed, even if the scan finds zero plays. On a fetch or lookup error, including a Matcher result count that differs from the batch size, keep that listener's last snapshot and continue with the other listeners. [Navidrome Matcher API](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#matcher)
- Estimate duration from the current matched track metadata already fetched by `Matcher`; no extra host calls are needed. The pinned PDK exposes [`Track.Duration` as float64 seconds](https://github.com/navidrome/navidrome/blob/b2debbb31c4c75cfede0c9f757c1abd03de476d4/plugins/pdk/go/types/types.go) and [`ScrobbleRef` has only ID, media file ID and submission time](https://github.com/navidrome/navidrome/blob/b2debbb31c4c75cfede0c9f757c1abd03de476d4/plugins/pdk/go/host/nd_host_scrobbleretriever.go); it does not measure playback time. Convert positive finite seconds to the nearest integer millisecond; values that round to zero or cannot fit in a signed 64-bit integer are unknown. Guard sums against overflow and fail the refresh rather than wrap or silently saturate.
- Add the nominal track duration once per resolved scrobble with valid duration. Attribute the full duration to its submission month in the report timezone, without splitting at month boundaries. Album totals sum the played tracks, not album length times plays. Unresolved tracks and invalid or missing durations contribute plays but no known duration. These are estimates based on current metadata, not actual listening time.
- Refresh on plugin load and nightly at 04:00 server time. Select the current year in the report timezone by default. The first successful refresh at or after the December 1 cutoff covers the full window.
- Disable and re-enable the plugin to refresh on demand. To regenerate a past year, set the optional `report_year` before re-enabling, then clear it after the backfill. On-load refreshes accept years from 1 through the current year in the report timezone. Nightly runs use the current year.
- The scheduler callback has 30 seconds to enqueue one job per assigned listener for the selected year. Navidrome persists jobs in SQLite with only the username and year in the payload. One worker rechecks opt-in and reads the current plugin settings before collecting. [Navidrome task queue](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#task)
- On Navidrome v0.65.0, each job has up to 60 seconds, subject to the server's `Plugins.MaxTaskDuration` cap. The queue makes one attempt per job. Within that attempt the existing upload retries once after a transport error or HTTP 5xx. A failed job leaves the last saved snapshot available and the worker continues with the next job. [Navidrome task limits](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#task)

### Counting

- Count one play per recorded scrobble. Use the report timezone for monthly counts and the earliest counted scrobble for `first_play`.
- A month can have plays only if it includes at least one second in the collection window. When available, `first_play` falls in the earliest month with plays.
- Count distinct scrobbled media file IDs in `unique_tracks`, including unresolved IDs. Scrobbles with unresolved IDs count toward `total_plays`, `monthly_plays`, and `unresolved_plays`. Rankings use resolved tracks.
- Group rankings by Navidrome track, album, or artist ID. Credit each play to the first track participant with role `artist`. A play contributes to a ranking when the corresponding ID is available. Sort by descending plays, then ascending ID.
- Use the resolved track's Navidrome genre tags. Split pipe-delimited tags, trim whitespace, skip blank names and the placeholders `NA` and `N/A`, and group names by lowercase spelling. Count each play once per genre, preserving the first spelling seen for display. Sort by descending plays, then by the lowercase name.

## Listener identity

On first sight of an opted-in listener, map their Navidrome username to a random Wrapped UUIDv4. Reuse it across refreshes. Report URLs and exports use only the Wrapped UUID. The Navidrome username is mutable and is not an immutable account ID. Before renaming an account or reusing its username, use the [offline listener command](README.md#offline-listener-maintenance). A detached listener keeps its UUID and saved reports, with no username authorized to read or refresh them. A later upload for the freed username creates a separate listener UUID.

Select one authentication mode per deployment. In the default Navidrome mode, Wrapped verifies the listener's username and password with an HTTPS form POST to Navidrome's `/rest/getUser`. It sends a fresh Subsonic token and salt in the request body, verifies TLS, rejects redirects, and allows up to five seconds for the request. An explicit successful response supplies the username. The sign-in page distinguishes invalid credentials from a Navidrome outage. [Navidrome Subsonic API](https://www.navidrome.org/docs/developers/subsonic-api/)

After sign-in, Wrapped sets a host-only `Secure`, `HttpOnly`, `SameSite=Lax` cookie scoped to `/`. The cookie contains a base64url-encoded 32-byte random token. Wrapped stores only the token's SHA-256 digest, the username, and a one-hour expiry in memory. Lookups enforce expiry and a background sweep removes expired sessions every minute. `POST /logout` revokes the session, clears the cookie, and returns to `/`. Both form submissions have same-origin protection. Service restarts sign out all Wrapped sessions. [OWASP session token storage](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html#server-side-session-token-storage)

In proxy mode, the trusted proxy manages sign-in and sign-out. Wrapped requires exactly one nonempty `Remote-User` header from that proxy. In Navidrome mode, Wrapped ignores the header. Both modes use the authenticated username to check that it maps to the requested UUID.

The DSM package exposes report routes through a Unix socket. The package group controls which proxy accounts can connect. The proxy maps its authenticated identity to a Navidrome username and overwrites `Remote-User` on every forwarded request.

If a supported Navidrome API exposes the stable account ID, the plugin can send it with the current username. On rename, the service updates the mapping and preserves the Wrapped UUID, report URLs, and snapshots. With username-based proxy auth, update the mapping before granting report access to a reused username. In v0.65.0, the plugin Users API identifies users by username. [Navidrome Users API](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/host/users.go)

### Report access and deletion

Open `/` to sign in and view the newest saved report. The gallery's year selector lists the signed-in listener's saved years. A listener without a saved report sees **No report available yet** and guidance to check the plugin assignment and refresh. This page does not determine assignment or queue status. A saved report with zero plays still opens in the gallery. In Navidrome mode, a signed-out report bookmark returns to that report after sign-in. Unauthenticated exports and covers return `401`, and reports, exports, and covers requested by another listener return `404`. Removing the plugin assignment stops future refreshes and retains existing snapshots.

Operators can delete a specific year or all saved snapshots for a listener UUID using the [offline listener command](README.md#offline-listener-maintenance). Preview the selected years with a dry run and confirm explicitly. The deletion transaction removes the selected snapshots and their dependent rows, and removes affected cover blobs once no ranking references them. Later uploads can recreate snapshots for an assigned listener. Backups have their own retention and deletion procedures.

## Snapshot

All API routes use the `/api/v1` prefix.

### Ingest

The plugin sends one `application/json` request per listener and year to `POST /api/v1/reports` with its bearer token. Use the [JSON export shape](#export), replacing `listener_uuid` with a nonempty `navidrome_username` and allowing optional `cover_base64` on track and album entries. The service resolves the Wrapped UUID and applies the [snapshot validation rules](#storage) before writing.

The standard plugin uses HTTPS. The DSM variant accepts HTTP or HTTPS with the literal host `127.0.0.1` or `[::1]`. The packaged manifest grants only `127.0.0.1`. IPv6 requires a matching service listener and an explicit `::1` grant. Both variants reject URL credentials and fragments, decline redirects, and send the bearer token in the request header. [Navidrome v0.65.0 plugin HTTP permissions](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#http)

Set `generated_at` when collection starts. Send RFC 3339 timestamps at millisecond precision. Retry once with the same body after a transport error or `5xx` response. Leave further attempts to the next refresh.

- `204` for a committed snapshot or a valid upload with an equal or older generation timestamp.
- `400` for malformed JSON or invalid report data, including `generated_at` more than five minutes ahead of the service clock. Require one JSON object followed by EOF.
- `401` for a missing or invalid bearer token.
- `413` if reading exceeds 8 MiB. Apply `http.MaxBytesReader` before decoding. [Go HTTP docs](https://pkg.go.dev/net/http#MaxBytesReader)
- `415` for a missing or unsupported content type.

```sh
curl -i 'https://wrapped.example.com/api/v1/reports' \
  -H "Authorization: Bearer $(cat "$WRAPPED_INGEST_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data-binary @- <<'JSON'
{
  "navidrome_username": "sam",
  "schema_version": 1,
  "year": 2026,
  "generated_at": "2026-12-01T04:00:00Z",
  "report": {
    "timezone": "UTC",
    "first_play": "2026-01-03T19:00:00Z",
    "total_plays": 3,
    "unique_tracks": 1,
    "unresolved_plays": 0,
    "monthly_plays": [3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
    "monthly_duration_ms": [600000, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
    "monthly_duration_known_plays": [3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
    "top_tracks": [{"name": "Northbound", "artist_name": "The Signals", "plays": 3, "duration_ms": 600000, "duration_known_plays": 3}],
    "top_artists": [{"name": "The Signals", "plays": 3}],
    "top_albums": [{
      "name": "Night Routes",
      "artist_name": "The Signals",
      "plays": 3,
      "duration_ms": 600000,
      "duration_known_plays": 3,
      "cover_base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNgAAAAAgABSK+kcQAAAABJRU5ErkJggg=="
    }]
  }
}
JSON
```

#### Covers

- Track and album rankings may include `cover_base64`. The plugin requests artwork with `getCoverArt?size=512` and omits unavailable covers, Navidrome's stock placeholder, covers of 1 MiB or more, and covers that would put the request over budget. The service accepts JPEG, PNG, and static WebP under 1 MiB after base64 decoding. Check that each dimension is between 1 and 2048 pixels with `image.DecodeConfig` before decoding the pixels. [Go image docs](https://pkg.go.dev/image#hdr-Security_Considerations)
- Re-encode every accepted cover from its pixels, discarding source metadata and trailing data. Normalize WebP to `image/png` to preserve transparency. Downsize as needed to fit 128 KiB while preserving aspect ratio. Omit any cover that fails validation or cannot fit after resizing and keep the report.

### Export

The service builds this JSON export envelope from the stored rows.

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "required": ["schema_version", "listener_uuid", "year", "generated_at", "report"],
  "additionalProperties": false,
  "properties": {
    "schema_version": { "const": 1 },
    "listener_uuid": {
      "type": "string",
      "maxLength": 36,
      "pattern": "^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$"
    },
    "year": { "type": "integer", "minimum": 1, "maximum": 9999 },
    "generated_at": { "type": "string", "format": "date-time" },
    "report": {
      "type": "object",
      "additionalProperties": false,
      "required": [
        "timezone", "first_play", "total_plays", "unique_tracks", "unresolved_plays",
        "monthly_plays", "top_tracks", "top_artists", "top_albums"
      ],
      "dependentRequired": {
        "monthly_duration_ms": ["monthly_duration_known_plays"],
        "monthly_duration_known_plays": ["monthly_duration_ms"]
      },
      "properties": {
        "timezone": { "type": "string", "minLength": 1 },
        "first_play": { "type": ["string", "null"], "format": "date-time" },
        "total_plays": { "type": "integer", "minimum": 0 },
        "unique_tracks": { "type": "integer", "minimum": 0 },
        "unresolved_plays": { "type": "integer", "minimum": 0 },
        "monthly_plays": {
          "type": "array",
          "minItems": 12,
          "maxItems": 12,
          "items": { "type": "integer", "minimum": 0 }
        },
        "monthly_duration_ms": { "$ref": "#/$defs/monthlyDuration" },
        "monthly_duration_known_plays": { "$ref": "#/$defs/monthlyDuration" },
        "top_tracks": { "$ref": "#/$defs/ranking" },
        "top_artists": {
          "$ref": "#/$defs/ranking",
          "items": { "properties": { "artist_name": false, "duration_ms": false, "duration_known_plays": false } }
        },
        "top_albums": { "$ref": "#/$defs/ranking" },
        "top_genres": {
          "$ref": "#/$defs/ranking",
          "items": { "properties": { "name": { "minLength": 1 }, "artist_name": false, "duration_ms": false, "duration_known_plays": false } }
        }
      }
    }
  },
  "$defs": {
    "monthlyDuration": {
      "type": "array", "minItems": 12, "maxItems": 12,
      "items": { "type": "integer", "minimum": 0, "maximum": 9223372036854775807 }
    },
    "ranking": {
      "type": "array",
      "maxItems": 20,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["name", "plays"],
        "dependentRequired": {
          "duration_ms": ["duration_known_plays"],
          "duration_known_plays": ["duration_ms"]
        },
        "properties": {
          "name": { "type": "string" },
          "plays": { "type": "integer", "minimum": 1 },
          "artist_name": { "type": "string" },
          "duration_ms": { "type": "integer", "minimum": 0, "maximum": 9223372036854775807 },
          "duration_known_plays": { "type": "integer", "minimum": 0, "maximum": 9223372036854775807 }
        }
      }
    }
  }
}
```

`generated_at` and `first_play` use RFC 3339 in UTC. Generation times range from the Unix epoch through the end of 9999 in UTC. `first_play` is `null` when unavailable. `monthly_plays` runs from January through December, with December always zero. Ranking arrays use stored rank order, with empty arrays for empty rankings. Include `artist_name` for tracks and albums when available.

Duration fields are optional paired additions to schema v1: `monthly_duration_ms` and `monthly_duration_known_plays` each contain 12 January–December integers, and track/album entries may contain `duration_ms` and `duration_known_plays`. Artist and genre entries must not contain duration fields. The known count is the number of plays with valid duration metadata, and the milliseconds sum only those plays. An absent pair means legacy unknown; both zero on a bucket with plays means no known duration. A zero-play month is known zero when the pair is present. For example, 3 plays with `duration_ms: 400000` and `duration_known_plays: 2` estimate 400 seconds for two known plays, not all three. A pair with known count equal to plays covers all plays, but remains an estimate.

Deploy the updated service before the updated plugin: older strict v1 decoders reject the additional fields. Updated services accept old uploads and retain unknown values for old snapshots.

`top_genres` is optional and omitted from exports with no genre rows. Genre names must be nonblank and unique after trimming and lowercasing. Each genre count is bounded by the resolved play count. The sum can exceed that count because tracks can have multiple genre tags.

- HTML page at `GET /wrapped/{listenerUUID}/{year}`.
- JSON export at `GET /api/v1/reports/{listenerUUID}/{year}/report.json`.
- CSV export at `GET /api/v1/reports/{listenerUUID}/{year}/report.csv`.
- CSV archive at `GET /api/v1/reports/{listenerUUID}/{year}/report.zip`. The Wrapped page's **CSV ZIP** link downloads a `report.zip` attachment with content type `application/zip`.
- Cover image at `GET /api/v1/reports/{listenerUUID}/{year}/covers/{digest}`, where `digest` is the lowercase hexadecimal SHA-256 digest of the stored bytes. The authenticated listener can fetch a cover only if a ranking in that report references it. The response uses the stored MIME type and `Cache-Control: private, no-store`.

The CSV columns are `section,key,value,rank,name,artist_name,plays`. Report fields use `report` rows with a key and value. The `generated_at_unix` and `first_play_unix` values use Unix milliseconds, with a blank value for a missing first play. Monthly counts use `month` rows with keys 1 through 12 and a play count. Rankings use `track`, `artist`, `album`, and `genre` rows with a one-based rank. The CSV prefixes ranking text that could be interpreted as a spreadsheet formula with an apostrophe.

The archive contains six files at its root. Each starts with a header row, including rankings with no entries.

| File | Columns |
| --- | --- |
| `summary.csv` | `key,value` |
| `monthly_plays.csv` | `month,plays,duration_ms,duration_known_plays` |
| `top_tracks.csv` | `rank,name,artist_name,plays,duration_ms,duration_known_plays` |
| `top_artists.csv` | `rank,name,plays` |
| `top_albums.csv` | `rank,name,artist_name,plays,duration_ms,duration_known_plays` |
| `top_genres.csv` | `rank,name,plays` |

In these three datasets, absent legacy duration pairs are blank and present zeros are numeric `0`; for example `1,3,400000,2` represents a partial monthly estimate, while `2,0,0,0` represents a known zero-play month. The seven-column `report.csv` stays unchanged and does not include durations.

The archive uses the same summary keys, timestamp and formula-escaping rules as the CSV export. Monthly rows are ordered from 1 through 12, with December at zero. Ranking rows use stored one-based ranks, including entries beyond the ten shown on the cards.

## Cards

The HTML report is an English horizontal gallery of portrait cards with a recap, artist, track, album and genre rankings, and monthly activity. The recap headlines total recorded plays and pairs the leading album or track cover with a blue vinyl illustration. Each ranking card shows the first ten entries in export order, or all entries when there are fewer than ten. Equal play counts share a displayed rank. JSON and CSV include all stored ranking entries. The featured track and ranked albums display stored cover art when available. The Genres card highlights the leading genre and shows bars scaled to its play count. Reports with no stored genre rows show an empty state. The activity card highlights the busiest month and shows counts from January through November as columns on wider screens and horizontal bars on narrow screens.

The gallery shows the snapshot's generation time and reporting window in the stored timezone. The window begins January 1 and ends before the earlier of December 1 and generation time rounded down to a whole second. Counts describe the available scrobble history.

Track and album cards show play counts alongside estimated duration and known-play coverage. The activity card shows the same for the selected month while retaining play-count-based bars and peak selection. Label partial estimates as covering only the known plays; show unknown when a nonempty bucket has no known duration or its pair is absent. A zero-play month with a present zero pair is known zero. Never present these estimates as measured listening time.

Keyboard activation of a section link moves focus to the gallery. Use the Left and Right Arrow keys while the gallery has focus. Previous and Next retain focus when they reach either end of the gallery.

Copy PNG copies the active card to the clipboard in browsers that support PNG clipboard writes over HTTPS or localhost. The image includes the card's artwork and selected month, when applicable. The browser renders the image locally.

## Storage

Open the database in a writable local data directory. Enable WAL and turn on foreign key enforcement for each connection. Register `ext/uuid` on every connection with `driver.Open(dsn, uuid.Register)`.

```sql
CREATE TABLE listeners (
    navidrome_username TEXT COLLATE NOCASE UNIQUE,
    listener_uuid      TEXT NOT NULL PRIMARY KEY CHECK (listener_uuid IS uuid_str(listener_uuid))
) STRICT;

CREATE TABLE reports (
    listener_uuid     TEXT    NOT NULL REFERENCES listeners (listener_uuid),
    year              INTEGER NOT NULL CHECK (year BETWEEN 1 AND 9999),
    schema_version    INTEGER NOT NULL CHECK (schema_version = 1),
    generated_at_unix INTEGER NOT NULL CHECK (generated_at_unix BETWEEN 0 AND 253402300799999),
    timezone          TEXT    NOT NULL,
    first_play_unix   INTEGER,
    total_plays       INTEGER NOT NULL CHECK (total_plays >= 0),
    unique_tracks     INTEGER NOT NULL CHECK (unique_tracks BETWEEN 0 AND total_plays),
    unresolved_plays  INTEGER NOT NULL CHECK (unresolved_plays BETWEEN 0 AND total_plays),
    PRIMARY KEY (listener_uuid, year)
) STRICT;

CREATE TABLE report_months (
    listener_uuid TEXT    NOT NULL,
    year          INTEGER NOT NULL,
    month         INTEGER NOT NULL CHECK (month BETWEEN 1 AND 12),
    plays         INTEGER NOT NULL CHECK (plays >= 0),
    duration_ms INTEGER,
    duration_known_plays INTEGER,
    PRIMARY KEY (listener_uuid, year, month),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

CREATE TABLE blobs (
    id       BLOB NOT NULL PRIMARY KEY CHECK (length(id) = 32),
    mimetype TEXT NOT NULL CHECK (length(mimetype) > 0),
    blob     BLOB NOT NULL CHECK (length(blob) > 0)
) STRICT;

CREATE TABLE report_rankings (
    listener_uuid TEXT    NOT NULL,
    year          INTEGER NOT NULL,
    kind          TEXT    NOT NULL CHECK (kind IN ('track', 'artist', 'album', 'genre')),
    rank          INTEGER NOT NULL CHECK (rank BETWEEN 1 AND 20),
    name          TEXT    NOT NULL,
    artist_name   TEXT,
    plays         INTEGER NOT NULL CHECK (plays > 0),
    duration_ms INTEGER,
    duration_known_plays INTEGER,
    cover_blob_id BLOB    REFERENCES blobs (id),
    CHECK (cover_blob_id IS NULL OR kind IN ('track', 'album')),
    PRIMARY KEY (listener_uuid, year, kind, rank),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

CREATE INDEX report_rankings_cover_blob_idx ON report_rankings (cover_blob_id);
```

Use `NULL` for an unavailable first play. Validate monthly counts in the report timezone. Require every nonzero month to intersect the collection window and any known first play to fall within both the window and the earliest nonzero month. Require monthly counts to sum to total plays, December to be zero, and ranks to follow play count.

Store duration pairs as nullable INTEGER columns on months and rankings; legacy rows retain NULL pairs. For each present pair require nonnegative signed 64-bit integers, known plays no greater than plays, zero milliseconds exactly when known plays is zero, and positive milliseconds otherwise. Require both monthly arrays together, 12 entries each, and zero durations and known counts in December and outside-window months. Reject incomplete pairs and duration fields on artists or genres. When ranking duration data is present, require monthly duration data and bound the sums of track and album known counts and milliseconds separately by the corresponding monthly totals; top-20 truncation means equality is not required. Check all sums for overflow. Store duration fields atomically with the rest of the snapshot, including on replacement; a retry or stale upload must preserve the newer snapshot.

Before any writes, reject uploads whose `generated_at` exceeds the service clock plus five minutes. Accept the boundary and store generation times as Unix milliseconds. After validation, look up the stored generation for the listener and year. Return `204` for equal or older generations before normalizing covers. Normalize covers outside the write transaction, then resolve the listener and conditionally upsert the report in one transaction. Replace its month and ranking rows only if the report is new or its generation time is strictly newer at the time of the upsert. Read the report and its child rows in one read transaction for pages and exports.

Use the raw SHA-256 digest of the re-encoded bytes as `blobs.id` and derive `mimetype` from the output format. Reuse an existing blob with the same digest. Write blobs and ranking references in the report transaction. Remove a blob when its last ranking reference is removed. Serve covers under the report's access rules.

## Deployment

The production support floor is Navidrome v0.65.0. The plugin ABI can run on
v0.64.x with the same collection and report behavior in the preview. The
[compatibility matrix](NAVIDROME_COMPATIBILITY.md) records the exact versions,
runtime checks, older loader failures and upstream security fixes.

See the [configuration reference](CONFIGURATION.md) for service environment variables, plugin settings, private endpoint grants, and startup examples. Keep the backend listeners reachable only by the trusted HTTPS proxy and any local Navidrome plugin using the DSM loopback endpoint.

`navidrome-wrapped check-config` validates the service configuration and exits with status 0 on success or 2 on a configuration error. It exits before opening SQLite, starting listeners, or contacting Navidrome.

`navidrome-wrapped diagnose` prints the service version, validates configuration and state permissions, checks a stopped or standalone SQLite snapshot read-only, and attempts a direct TLS handshake in Navidrome auth mode. It reports only redacted check statuses and exits with 0 for success, 1 for a failed database or TLS check, and 2 for a configuration error. See [operator diagnostics](CONFIGURATION.md#authentication-and-startup-examples).

On Unix, create a dedicated local state directory owned by the service account with mode `0700` before starting Wrapped. Place it under trusted parent directories and keep extended permissions such as ACLs private. The service requires the database and any existing `-wal`, `-shm`, or `-journal` files to be regular files owned by that account with mode `0600` and no additional hard links. It rejects symlinks for these files and the state directory and sets umask `0077` before opening SQLite.

For an existing deployment, stop Wrapped and any other SQLite clients before changing ownership or permissions. Verify that the paths are the intended state directory and regular SQLite files, then use `chown` as needed, `chmod 700` on the directory, and `chmod 600` on each existing state file. Keep any [WAL file](https://www.sqlite.org/wal.html#the_wal_file) with its database so SQLite can recover committed writes on restart.

Use the [backup, upgrade, and rollback procedures](BACKUP_RESTORE.md) to verify SQLite snapshots and saved reports before reopening access. Migrations run forward on startup. Rollback uses the pre-upgrade snapshot with its matching service and plugin artifacts.

- Set `WRAPPED_AUTH_MODE=navidrome` or leave it unset for Wrapped sign-in. Set `WRAPPED_NAVIDROME_URL` to Navidrome's HTTPS base URL, including its base path if configured. The Wrapped host must trust the upstream TLS certificate. Ensure Navidrome verifies credentials on this endpoint when using externalized authentication. Keep request bodies, authentication headers, and cookies out of proxy logs.
- Set `WRAPPED_AUTH_MODE=proxy` to use an authenticating proxy. Existing proxy deployments must set this on upgrade and can reuse their existing SQLite file. Configure the proxy to overwrite the identity header with the authenticated Navidrome username.
- Set `WRAPPED_REPORT_SOCKET` to split listeners. `WRAPPED_ADDR` must then be a literal loopback IP and a nonzero port, and its mux registers only ingest. Report pages, sign-in, exports, and covers use the separate Unix socket. Give its parent directory mode `0750` or `0700` and reserve the socket group for trusted proxy accounts. The socket is created with mode `0660`. Use a protected parent path and remove a stale socket only after confirming the old service is stopped.

The DSM 7 SPK uses proxy authentication and binds ingest to `127.0.0.1:18080` by default. It runs under a dedicated package account and keeps the SQLite file, bearer token, settings, and pre-upgrade backup under the package's private state directory. Navidrome runs as a separate native package on the same NAS network namespace. The administrator installs the bundled plugin and configures the HTTPS proxy. See the [DSM setup steps](README.md#synology-dsm-7).

Optionally set `WRAPPED_PROBE_ADDR` to an unscoped literal loopback IP with a nonzero port for a dedicated operator listener in either topology. Keep it out of public proxy and port forwarding configurations. It starts after storage initialization. `GET /healthz` returns HTTP 200 without consulting SQLite or Navidrome. `GET /readyz` returns HTTP 200 when the SQLite report table can be read within one second and HTTP 503 on failure. Both probes return an empty body with `Cache-Control: no-store`.

The WASM plugin and service binary embed Go's IANA timezone database as a fallback when system zoneinfo files are unavailable. [Go embedded timezone database](https://pkg.go.dev/time/tzdata)

The Wrapped service allows up to 5 seconds to read request headers and 20 seconds to read the entire request, including an ingest body of up to 8 MiB. The 20-second budget applies from the start of the request at the backend. A proxy that buffers uploads needs its own client-facing time limits. [Go HTTP server timeouts](https://pkg.go.dev/net/http#Server)

For `wrapped.example.com`, configure the HTTPS proxy as follows.

| Route | Navidrome mode | Proxy mode |
| --- | --- | --- |
| `/`, `/logout`, report pages, exports, and covers | Strip `Remote-User`. Forward the public `Host`, including a nondefault port, and rate-limit `POST /` by client IP. | Require proxy authentication for reads. Overwrite `Remote-User` with the authenticated Navidrome username. |
| `POST /api/v1/reports` | Forward `Authorization` for bearer-token validation. Allow up to 8 MiB and strip `Remote-User`. | Use the same ingest route rules. |

Preserve `Cache-Control: private, no-store` in both modes. The preview edge allows 10 sign-in POSTs per minute per connection IP with a burst allowance of 10 and returns HTTP 429 above the limit. Use the peer address at a directly exposed edge. Behind another proxy, accept client-IP metadata only from explicitly trusted immediate proxies and restrict access to those proxies. Clients sharing an address share its allowance. See the [preview Nginx configuration](preview/nginx.conf).

Preserve the browser security headers on sign-in, no-report, and gallery pages. The Content Security Policy blocks embedding and permits only same-origin forms. `Referrer-Policy: same-origin` keeps referrers on the Wrapped origin and preserves the origin on same-origin form posts. The gallery permits its hashed script and stylesheet, inline chart fills, same-origin cover requests, and data images for PNG export.

Wrapped admits up to eight concurrent Navidrome credential checks per process. When all slots are occupied, additional checks receive HTTP 503 immediately. Each admitted upstream request retains its five-second timeout. Navidrome v0.65.0 can still throttle clients targeting the same username together when it sees their credential requests from the same upstream address. Wrapped does not forward browser IP metadata to Navidrome. Verify the effect of those shared limits in the deployment topology. [Navidrome v0.65.0 middleware](https://github.com/navidrome/navidrome/blob/v0.65.0/server/subsonic/middlewares.go)

## Dependencies

- Go 1.27.5 or later, as declared in `go.mod`.
- The plugin uses `github.com/navidrome/navidrome/plugins/pdk/go`, pinned to the Navidrome v0.65.0 revision.
- The web service uses `net/http` and `html/template` for pages, `encoding/json/v2`, `encoding/csv`, and `archive/zip` for exports, and `crypto/sha256` for cover IDs.
- Storage uses `database/sql` with `github.com/ncruces/go-sqlite3` v0.39.0. The driver bundles a Wasm build of SQLite translated to Go.
- The service applies its embedded SQLite migrations with `github.com/pressly/goose/v3` v3.30.2 before opening the HTTP listener.
- `sqlc` generates typed Go query methods from SQLite SQL for `database/sql`. Enable `emit_prepared_queries` for the read query set and initialize it with the generated `Prepare` function. [sqlc](https://sqlc.dev/) · [Prepared queries](https://docs.sqlc.dev/en/latest/howto/prepared_query.html)

Pin `sqlc`, `golangci-lint`, and GoReleaser (2.20.6) under `[tools]` in `mise.toml`. Install exact tool versions from `mise.lock` with `mise install --locked` and run them with `mise exec -- <command>`. [mise tool configuration](https://mise.jdx.dev/dev-tools/)

### Useful Go packages

- `golang.org/x/exp/collection` provides experimental generic collections. The `set` subpackage can deduplicate track IDs during report generation. [Go package docs](https://pkg.go.dev/golang.org/x/exp/collection)
- `golang.org/x/exp/stats` computes means, medians, quantiles, and sample standard deviations in Go, for example over monthly play counts. [Go package docs](https://pkg.go.dev/golang.org/x/exp/stats)

### SQLite extensions

Register extensions on each database connection as needed. [Driver extension catalog](https://github.com/ncruces/go-sqlite3/blob/v0.39.0/ext/README.md)

| Extension | Use |
| --- | --- |
| `ext/uuid` | Canonical listener UUID validation in the v1 schema. |
| `ext/stats` | Median, percentiles, and standard deviation over stored counts. |
| `ext/hash` | Cover digest verification with `sha256(blob)`. |
| `ext/approx` | Mergeable estimates for distinct counts, percentiles, and top-K. |
| `ext/regexp`, `ext/unicode` | Pattern validation and Unicode-aware title and artist search. |
| `ext/pivot`, `ext/blobio` | Dynamic export columns and incremental I/O for large covers. |

## Build

`make build-plugin` builds `dist/navidrome-wrapped.ndp` using `go tool zip` from `github.com/ninedraft/stdcmd/archive/zip` and includes `LICENSE` in the archive. The plugin creates the refresh queue and registers its schedules on load. The scheduler logs the selected year, and the worker resolves the report window when it starts each listener's job.

`make build-service` builds `dist/navidrome-wrapped` and puts the license at `dist/LICENSE` for distribution alongside the service binary. See the [README](README.md) for the build and sqlc commands.

`navidrome-wrapped --version` prints the service build version and source commit without reading service configuration or opening SQLite. See the [release version policy](README.md#ci-and-releases) for service archives, plugin manifests, and DSM packages.

The production Dockerfile builds the service image for `linux/amd64` and `linux/arm64`. It runs as UID/GID `10001:10001`, listens on container port `8080`, and expects a private state volume at `/state` and a runtime-mounted token file at `/run/secrets/ingest-token` unless configured otherwise. See the [container instructions](README.md#production-container-image).

`make build-synology-plugin` builds the loopback variant from the same manifest and Go sources with the `synology` tag. `make build-spk` packages it with a static Linux service binary for `x86_64` and for the arm64 platforms `armada37xx`, `rtd1296`, `rtd1619`, and `rtd1619b`. GoReleaser supplies the release version, with the Git commit count as the DSM build number. `SPK_VERSION` and `SPK_REVISION` can set those values for local builds.

GitHub Actions runs build, coverage, race, lint, SPK inspection, and loopback preview checks. After CI passes on a pushed version tag (`v*`), GoReleaser publishes service archives for Linux and macOS on amd64 and arm64, `navidrome-wrapped.ndp`, both DSM SPKs, and a SHA-256 checksum file covering those artifacts. See the [release rehearsal in the README](README.md#ci-and-releases).

After GoReleaser succeeds, a separate publishing job pushes the Linux amd64 and arm64 OCI image to GHCR under the exact Git tag and records the image index digest in the job summary. The job refuses to replace an existing tag. The platform images carry OCI source, revision, and version labels. See the [digest-pinned pull instructions](README.md#production-container-image).
