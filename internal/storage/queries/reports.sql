-- name: ListReportYears :many
SELECT reports.listener_uuid, reports.year
FROM reports
JOIN listeners USING (listener_uuid)
WHERE listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT)
ORDER BY reports.year DESC;

-- name: GetReport :one
SELECT reports.*
FROM reports
JOIN listeners USING (listener_uuid)
WHERE reports.listener_uuid = ? AND reports.year = ? AND listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT);

-- name: ListReportMonths :many
SELECT report_months.*
FROM report_months
JOIN listeners USING (listener_uuid)
WHERE report_months.listener_uuid = ? AND report_months.year = ? AND listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT)
ORDER BY report_months.month;

-- name: ListReportRankings :many
SELECT report_rankings.*
FROM report_rankings
JOIN listeners USING (listener_uuid)
WHERE report_rankings.listener_uuid = ? AND report_rankings.year = ? AND listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT)
ORDER BY report_rankings.kind, report_rankings.rank;

-- name: GetReportCover :one
SELECT blobs.*
FROM blobs
WHERE blobs.id = ? AND EXISTS (
    SELECT 1
    FROM report_rankings
    JOIN listeners USING (listener_uuid)
    WHERE report_rankings.cover_blob_id = blobs.id
      AND report_rankings.listener_uuid = ? AND report_rankings.year = ? AND listeners.navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT)
);
