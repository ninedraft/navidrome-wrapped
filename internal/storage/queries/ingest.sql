-- name: InsertListener :exec
INSERT INTO listeners (navidrome_username, listener_uuid)
VALUES (?, ?)
ON CONFLICT (navidrome_username) DO NOTHING;

-- name: GetListenerUUID :one
SELECT listener_uuid FROM listeners WHERE navidrome_username = ?;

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

-- name: DeleteReportRankings :exec
DELETE FROM report_rankings WHERE listener_uuid = ? AND year = ?;

-- name: InsertReportMonth :exec
INSERT INTO report_months (listener_uuid, year, month, plays) VALUES (?, ?, ?, ?);

-- name: InsertReportRanking :exec
INSERT INTO report_rankings (listener_uuid, year, kind, rank, name, artist_name, plays)
VALUES (?, ?, ?, ?, ?, ?, ?);
