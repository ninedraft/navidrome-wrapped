-- name: ListListeners :many
SELECT listeners.listener_uuid, listeners.navidrome_username, count(reports.year) AS report_count
FROM listeners
LEFT JOIN reports USING (listener_uuid)
GROUP BY listeners.listener_uuid
ORDER BY listeners.navidrome_username, listeners.listener_uuid;

-- name: RenameListener :execrows
UPDATE listeners
SET navidrome_username = CAST(sqlc.arg(navidrome_username) AS TEXT)
WHERE listener_uuid = sqlc.arg(listener_uuid) AND navidrome_username IS NOT NULL;

-- name: DetachListener :execrows
UPDATE listeners
SET navidrome_username = NULL
WHERE listener_uuid = ? AND navidrome_username IS NOT NULL;

-- name: ListListenerReportYears :many
SELECT year FROM reports
WHERE listener_uuid = ? AND (CAST(sqlc.arg(year) AS INTEGER) = 0 OR year = sqlc.arg(year))
ORDER BY year;

-- name: DeleteReport :exec
DELETE FROM reports WHERE listener_uuid = ? AND year = ?;
