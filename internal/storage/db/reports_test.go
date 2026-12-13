package db_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

func TestPreparedReportReads(t *testing.T) {
	t.Parallel()

	const listenerUUID = "32bae4ec-bd01-45e0-8d55-70fb8c7039ef"
	ctx := t.Context()
	pool, err := storage.Open(filepath.Join(t.TempDir(), "wrapped.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close storage: %v", err)
		}
	})
	if err := migrator.Up(ctx, slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO listeners VALUES ('sam', ?)`, listenerUUID); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO reports SELECT listener_uuid, 2026, 1, 1796097600000, 'UTC', NULL, 4, 3, 1 FROM listeners`,
		`INSERT INTO report_months (listener_uuid, year, month, plays) SELECT listener_uuid, 2026, 12, 0 FROM listeners
		 UNION ALL SELECT listener_uuid, 2026, 1, 4 FROM listeners`,
		`INSERT INTO blobs VALUES (zeroblob(32), 'image/png', X'01')`,
		`INSERT INTO report_rankings (listener_uuid, year, kind, rank, name, artist_name, plays, cover_blob_id) SELECT listener_uuid, 2026, 'track', 2, 'Second', NULL, 1, NULL FROM listeners
		 UNION ALL SELECT listener_uuid, 2026, 'track', 1, 'First', 'Artist', 2, zeroblob(32) FROM listeners`,
	} {
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	queries, err := db.Prepare(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := queries.Close(); err != nil {
			t.Errorf("close prepared queries: %v", err)
		}
	})
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil {
			t.Errorf("roll back read transaction: %v", err)
		}
	}()
	reads := queries.WithTx(tx)

	key := db.GetReportParams{ListenerUUID: listenerUUID, Year: 2026, NavidromeUsername: "SAM"}
	report, err := reads.GetReport(ctx, key)
	if err != nil || report.UnresolvedPlays != 1 || report.FirstPlayUnix.Valid {
		t.Fatalf("GetReport = %+v, %v; want one unresolved play and SQL NULL for first play", report, err)
	}
	months, err := reads.ListReportMonths(ctx, db.ListReportMonthsParams(key))
	if err != nil || len(months) != 2 || months[0].Month != 1 || months[1].Month != 12 || months[1].Plays != 0 {
		t.Fatalf("ListReportMonths = %+v, %v; want January followed by December with zero plays", months, err)
	}
	rankings, err := reads.ListReportRankings(ctx, db.ListReportRankingsParams(key))
	if err != nil || len(rankings) != 2 || rankings[0].Rank != 1 || rankings[1].Rank != 2 {
		t.Fatalf("ListReportRankings = %+v, %v; want ascending ranks", rankings, err)
	}
	coverKey := db.GetReportCoverParams{
		ID:                rankings[0].CoverBlobID,
		ListenerUUID:      key.ListenerUUID,
		Year:              key.Year,
		NavidromeUsername: key.NavidromeUsername,
	}
	cover, err := reads.GetReportCover(ctx, coverKey)
	if err != nil || cover.Mimetype != "image/png" || len(cover.Blob) != 1 || cover.Blob[0] != 1 {
		t.Fatalf("GetReportCover = %+v, %v; want the referenced cover", cover, err)
	}

	coverKey.Year--
	if _, err := reads.GetReportCover(ctx, coverKey); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetReportCover for a different year returned %v, want sql.ErrNoRows", err)
	}
	key.NavidromeUsername = "someone-else"
	if _, err := reads.GetReport(ctx, key); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetReport for a different listener returned %v, want sql.ErrNoRows", err)
	}
	if months, err := reads.ListReportMonths(ctx, db.ListReportMonthsParams(key)); err != nil || len(months) != 0 {
		t.Fatalf("ListReportMonths for a different listener = %+v, %v; want no rows", months, err)
	}
	if rankings, err := reads.ListReportRankings(ctx, db.ListReportRankingsParams(key)); err != nil || len(rankings) != 0 {
		t.Fatalf("ListReportRankings for a different listener = %+v, %v; want no rows", rankings, err)
	}
	coverKey.Year = key.Year
	coverKey.NavidromeUsername = key.NavidromeUsername
	if _, err := reads.GetReportCover(ctx, coverKey); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetReportCover for a different listener returned %v, want sql.ErrNoRows", err)
	}
}
