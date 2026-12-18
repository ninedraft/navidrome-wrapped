package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

// save persists a validated upload.
func (upload reportUpload) save(ctx context.Context, pool *sql.DB) (committed bool, err error) {
	generatedAt := upload.GeneratedAt.UnixMilli()
	storedGeneration, err := db.New(pool).GetReportGeneration(ctx, db.GetReportGenerationParams{
		NavidromeUsername: upload.Username,
		Year:              upload.Year,
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("read stored report generation: %w", err)
	}
	if err == nil && generatedAt <= storedGeneration {
		return false, nil
	}

	report := upload.Report
	for _, entries := range [][]ranking{report.TopTracks, report.TopAlbums} {
		for i := range entries {
			if encoded := entries[i].CoverBase64; encoded.present {
				entries[i].cover = normalizeCover(encoded.value)
			}
		}
	}

	row := db.UpsertReportParams{
		Year:            upload.Year,
		SchemaVersion:   upload.SchemaVersion,
		GeneratedAtUnix: generatedAt,
		Timezone:        report.Timezone,
		TotalPlays:      *report.TotalPlays,
		UniqueTracks:    *report.UniqueTracks,
		UnresolvedPlays: *report.UnresolvedPlays,
	}
	if firstPlay := report.FirstPlay.value; firstPlay != nil {
		row.FirstPlayUnix = sql.NullInt64{Int64: firstPlay.UnixMilli(), Valid: true}
	}

	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin report transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("roll back report transaction: %w", rollbackErr))
		}
	}()
	q := db.New(tx)
	if err := q.InsertListener(ctx, db.InsertListenerParams{
		NavidromeUsername: upload.Username,
		ListenerUUID:      uuid.NewV4().String(),
	}); err != nil {
		return false, fmt.Errorf("ensure report listener exists: %w", err)
	}
	row.ListenerUUID, err = q.GetListenerUUID(ctx, upload.Username)
	if err != nil {
		return false, fmt.Errorf("resolve report listener UUID: %w", err)
	}
	changed, err := q.UpsertReport(ctx, row)
	if err != nil {
		return false, fmt.Errorf("upsert report: %w", err)
	}
	if changed == 0 {
		return false, nil
	}

	key := db.DeleteReportMonthsParams{ListenerUUID: row.ListenerUUID, Year: row.Year}
	if err := q.DeleteReportMonths(ctx, key); err != nil {
		return false, fmt.Errorf("clear previous report months: %w", err)
	}
	previousCovers, err := q.DeleteReportRankings(ctx, db.DeleteReportRankingsParams(key))
	if err != nil {
		return false, fmt.Errorf("clear previous report rankings: %w", err)
	}
	for i, plays := range report.MonthlyPlays {
		month := db.InsertReportMonthParams{
			ListenerUUID: row.ListenerUUID, Year: row.Year, Month: int64(i + 1), Plays: *plays,
		}
		if report.MonthlyDurationMS.present {
			month.DurationMs = sql.NullInt64{Int64: *report.MonthlyDurationMS.values[i], Valid: true}
			month.DurationKnownPlays = sql.NullInt64{Int64: *report.MonthlyDurationKnownPlays.values[i], Valid: true}
		}
		if err := q.InsertReportMonth(ctx, month); err != nil {
			return false, fmt.Errorf("write report month %d: %w", i+1, err)
		}
	}
	for _, group := range report.rankings() {
		for i, entry := range group.entries {
			ranking := db.InsertReportRankingParams{
				ListenerUUID: row.ListenerUUID, Year: row.Year, Kind: group.kind, Rank: int64(i + 1),
				Name: *entry.Name, Plays: entry.Plays,
				ArtistName: sql.NullString{String: entry.ArtistName.value, Valid: entry.ArtistName.present},
			}
			if entry.DurationMS.present {
				ranking.DurationMs = sql.NullInt64{Int64: entry.DurationMS.value, Valid: true}
				ranking.DurationKnownPlays = sql.NullInt64{Int64: entry.DurationKnownPlays.value, Valid: true}
			}
			if cover := entry.cover; cover != nil {
				digest := sha256.Sum256(cover.data)
				if err := q.InsertCoverBlob(ctx, db.InsertCoverBlobParams{
					ID: digest[:], Mimetype: cover.mimeType, Blob: cover.data,
				}); err != nil {
					return false, fmt.Errorf("write cover for report %s rank %d: %w", group.kind, i+1, err)
				}
				ranking.CoverBlobID = digest[:]
			}
			if err := q.InsertReportRanking(ctx, ranking); err != nil {
				return false, fmt.Errorf("write report %s rank %d: %w", group.kind, i+1, err)
			}
		}
	}
	for _, id := range previousCovers {
		if id == nil {
			continue
		}
		if err := q.DeleteUnreferencedCover(ctx, id); err != nil {
			return false, fmt.Errorf("remove unreferenced report cover %x: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit report snapshot: %w", err)
	}
	return true, nil
}
