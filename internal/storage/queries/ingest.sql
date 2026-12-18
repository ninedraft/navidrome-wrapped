-- name: InsertListener :exec
INSERT INTO listeners (navidrome_username, listener_uuid)
VALUES (CAST(sqlc.arg(navidrome_username) AS TEXT), sqlc.arg(listener_uuid))
ON CONFLICT (navidrome_username) DO NOTHING;

-- name: GetListenerUUID :one
SELECT listener_uuid FROM listeners WHERE navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT);

-- name: GetReportGeneration :one
SELECT reports.generated_at_unix
FROM listeners
JOIN reports ON reports.listener_uuid = listeners.listener_uuid
WHERE listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT) AND reports.year = sqlc.arg(year);

-- name: UpsertReport :execrows
INSERT INTO reports (listener_uuid, year, schema_version, generated_at_unix, timezone,
                     first_play_unix, total_plays, unique_tracks, unresolved_plays)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (listener_uuid, year) DO UPDATE SET
    schema_version = excluded.schema_version,
    generated_at_unix = excluded.generated_at_unix,
    timezone = excluded.timezone,
    first_play_unix = excluded.first_play_unix,
    total_plays = excluded.total_plays,
    unique_tracks = excluded.unique_tracks,
    unresolved_plays = excluded.unresolved_plays
WHERE excluded.generated_at_unix > reports.generated_at_unix;

-- name: DeleteReportMonths :exec
DELETE FROM report_months WHERE listener_uuid = ? AND year = ?;

-- name: DeleteReportRankings :many
DELETE FROM report_rankings WHERE listener_uuid = ? AND year = ?
RETURNING cover_blob_id;

-- name: InsertReportMonth :exec
INSERT INTO report_months (listener_uuid, year, month, plays, duration_ms, duration_known_plays) VALUES (?, ?, ?, ?, ?, ?);

-- name: InsertReportRanking :exec
INSERT INTO report_rankings (listener_uuid, year, kind, rank, name, artist_name, plays, cover_blob_id, duration_ms, duration_known_plays)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertCoverBlob :exec
INSERT INTO blobs (id, mimetype, blob)
VALUES (?, ?, ?)
ON CONFLICT (id) DO NOTHING;

-- name: DeleteUnreferencedCover :exec
DELETE FROM blobs
WHERE id = ? AND NOT EXISTS (
    SELECT 1 FROM report_rankings WHERE cover_blob_id = blobs.id
);
