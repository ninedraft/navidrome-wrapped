# Navidrome Wrapped

Yearly listening reports for Navidrome v0.65.0. A Go WASM plugin builds reports. A small Go web service serves private HTML pages and JSON and CSV downloads.

## Collection

- Read existing history with `ScrobbleRetriever` for listeners assigned to the plugin who opt in to publishing. Navidrome must have scrobble history enabled. History can predate the plugin and can be incomplete.
- Use January 1 through the last second of the selected year in the configured report timezone. Count plays and resolve distinct track IDs with `Matcher`, scoped to the listener. Include unresolved plays in totals.
- Refresh on plugin load and nightly at 04:00 server time. For an on-demand refresh, an admin can disable and re-enable the plugin. Refresh the current year by default. Regenerate past years only on request.

## Listener identity

On first sight of an opted-in listener, map their Navidrome username to a random Wrapped UUIDv4. Reuse it across refreshes. Report URLs and exports use only the Wrapped UUID. In v1, update the mapping manually before a rename or username reuse.

The external proxy authenticates browser requests and overwrites `Remote-User` with the Navidrome username. Serve browser routes only through that trusted proxy. Check that the authenticated username maps to the requested UUID.

If a supported Navidrome API exposes the stable account ID, the plugin can send it with the current username. On rename, the service updates the mapping and preserves the Wrapped UUID, report URLs, and snapshots. With username-based proxy auth, update the mapping before granting report access to a reused username. In v0.65.0, the plugin Users API identifies users by username. [Navidrome Users API](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/host/users.go)

## Snapshot

Send the Navidrome username, report year, generation time, and report data to `POST /api/v1/reports` with the plugin's ingest token. The service uses the username for listener lookup and normalizes timestamps to Unix milliseconds.

The service builds this JSON export envelope from the stored rows.

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "required": ["schema_version", "listener_uuid", "year", "generated_at_unix", "report"],
  "additionalProperties": false,
  "properties": {
    "schema_version": { "const": 1 },
    "listener_uuid": {
      "type": "string",
      "maxLength": 36,
      "pattern": "^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$"
    },
    "year": { "type": "integer", "minimum": 1, "maximum": 9999 },
    "generated_at_unix": { "type": "integer", "minimum": 0, "maximum": 253402300799999 },
    "report": {
      "type": "object",
      "additionalProperties": false,
      "required": [
        "timezone", "first_play_unix", "total_plays", "unique_tracks", "unresolved_plays",
        "monthly_plays", "top_tracks", "top_artists", "top_albums"
      ],
      "properties": {
        "timezone": { "type": "string", "minLength": 1 },
        "first_play_unix": { "type": ["integer", "null"] },
        "total_plays": { "type": "integer", "minimum": 0 },
        "unique_tracks": { "type": "integer", "minimum": 0 },
        "unresolved_plays": { "type": "integer", "minimum": 0 },
        "monthly_plays": {
          "type": "array",
          "minItems": 12,
          "maxItems": 12,
          "items": { "type": "integer", "minimum": 0 }
        },
        "top_tracks": { "$ref": "#/$defs/ranking" },
        "top_artists": {
          "$ref": "#/$defs/ranking",
          "items": { "properties": { "artist_name": false } }
        },
        "top_albums": { "$ref": "#/$defs/ranking" }
      }
    }
  },
  "$defs": {
    "ranking": {
      "type": "array",
      "maxItems": 20,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["name", "plays"],
        "properties": {
          "name": { "type": "string" },
          "plays": { "type": "integer", "minimum": 1 },
          "artist_name": { "type": "string" }
        }
      }
    }
  }
}
```

`first_play_unix` is Unix milliseconds or `null` when unavailable. `monthly_plays` runs from January through December. Ranking arrays use stored rank order, with empty arrays for empty rankings. Include `artist_name` for tracks and albums when available.

Serve the page at `GET /wrapped/{listenerUUID}/{year}` and exports under the same path.

## Cards

The v1 overview card headlines total recorded plays.

## Storage

Open the database in a writable local data directory. Enable WAL and turn on foreign key enforcement for each connection. Register `ext/uuid` on every connection with `driver.Open(dsn, uuid.Register)`.

```sql
CREATE TABLE listeners (
    navidrome_username TEXT NOT NULL COLLATE NOCASE PRIMARY KEY,
    listener_uuid      TEXT NOT NULL UNIQUE CHECK (listener_uuid IS uuid_str(listener_uuid))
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
    kind          TEXT    NOT NULL CHECK (kind IN ('track', 'artist', 'album')),
    rank          INTEGER NOT NULL CHECK (rank BETWEEN 1 AND 20),
    name          TEXT    NOT NULL,
    artist_name   TEXT,
    plays         INTEGER NOT NULL CHECK (plays > 0),
    cover_blob_id BLOB    REFERENCES blobs (id),
    CHECK (cover_blob_id IS NULL OR kind IN ('track', 'album')),
    PRIMARY KEY (listener_uuid, year, kind, rank),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

CREATE INDEX report_rankings_cover_blob_idx ON report_rankings (cover_blob_id);
```

Use `NULL` for an unavailable first play. Validate the timezone and check that any first play falls in the report year in that timezone. Require monthly counts to sum to total plays and ranks to follow play count.

Resolve the listener and upsert the report in one transaction. Replace its month and ranking rows only if the report is new or its generation time is strictly newer. Read the report and its child rows in one read transaction for pages and exports.

Use the raw SHA-256 digest of the stored bytes as `blobs.id`. Validate the cover and reuse an existing blob with the same digest. Write blobs and ranking references in the report transaction. Remove a blob when its last ranking reference is removed. Serve covers under the report's access rules.

## Dependencies

- Go 1.27.4, as declared in `go.mod`.
- The plugin uses `github.com/navidrome/navidrome/plugins/pdk/go`, pinned to the Navidrome v0.65.0 revision.
- The web service uses `net/http` and `html/template` for pages, `encoding/json/v2` and `encoding/csv` for exports, and `crypto/sha256` for cover IDs.
- Storage uses `database/sql` with `github.com/ncruces/go-sqlite3` v0.39.0. The driver bundles a Wasm build of SQLite translated to Go.
- `sqlc` generates typed Go query methods from SQLite SQL for `database/sql`. Enable `emit_prepared_queries` for the read query set and initialize it with the generated `Prepare` function. [sqlc](https://sqlc.dev/) · [Prepared queries](https://docs.sqlc.dev/en/latest/howto/prepared_query.html)

Pin `sqlc` and other linter and code generator versions under `[tools]` in `mise.toml`. Install them with `mise install` and run them with `mise exec -- <command>`. [mise tool configuration](https://mise.jdx.dev/dev-tools/)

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

`make build-plugin` builds `dist/navidrome-wrapped.ndp` using `go tool zip` from `github.com/ninedraft/stdcmd/archive/zip`. The current bootstrap registers the schedule and logs refresh requests.
