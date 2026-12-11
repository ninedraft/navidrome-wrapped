package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

func (upload reportUpload) save(ctx context.Context, pool *sql.DB, row db.UpsertReportParams) (err error) {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin report transaction: %w", err)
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
		return fmt.Errorf("ensure report listener exists: %w", err)
	}
	row.ListenerUUID, err = q.GetListenerUUID(ctx, upload.Username)
	if err != nil {
		return fmt.Errorf("resolve report listener UUID: %w", err)
	}
	changed, err := q.UpsertReport(ctx, row)
	if err != nil {
		return fmt.Errorf("upsert report: %w", err)
	}
	if changed == 0 {
		return nil
	}

	key := db.DeleteReportMonthsParams{ListenerUUID: row.ListenerUUID, Year: row.Year}
	if err := q.DeleteReportMonths(ctx, key); err != nil {
		return fmt.Errorf("clear previous report months: %w", err)
	}
	if err := q.DeleteReportRankings(ctx, db.DeleteReportRankingsParams(key)); err != nil {
		return fmt.Errorf("clear previous report rankings: %w", err)
	}
	for i, plays := range upload.Report.MonthlyPlays {
		if err := q.InsertReportMonth(ctx, db.InsertReportMonthParams{
			ListenerUUID: row.ListenerUUID, Year: row.Year, Month: int64(i + 1), Plays: *plays,
		}); err != nil {
			return fmt.Errorf("write report month %d: %w", i+1, err)
		}
	}
	for _, group := range upload.Report.rankings() {
		for i, entry := range group.entries {
			if err := q.InsertReportRanking(ctx, db.InsertReportRankingParams{
				ListenerUUID: row.ListenerUUID, Year: row.Year, Kind: group.kind, Rank: int64(i + 1),
				Name: *entry.Name, ArtistName: entry.ArtistName.NullString, Plays: entry.Plays,
			}); err != nil {
				return fmt.Errorf("write report %s rank %d: %w", group.kind, i+1, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit report snapshot: %w", err)
	}
	return nil
}
