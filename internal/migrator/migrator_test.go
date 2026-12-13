package migrator_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/pressly/goose/v3"
)

func TestUp(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "wrapped #.sqlite")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close storage: %v", err)
		}
	})
	// Each operation opens a fresh connection, including those after the migration.
	db.SetMaxIdleConns(0)
	if err := migrator.Up(ctx, logger, db); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_list
		WHERE schema = 'main' AND strict = 1
		AND name IN ('listeners', 'reports', 'report_months', 'blobs', 'report_rankings')`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 5 {
		t.Fatalf("found %d report schema tables, want 5", tables)
	}
	var indexColumn string
	if err := db.QueryRowContext(ctx, `SELECT name FROM pragma_index_info('report_rankings_cover_blob_idx')`).Scan(&indexColumn); err != nil {
		t.Fatal(err)
	}
	if indexColumn != "cover_blob_id" {
		t.Fatalf("cover index uses %q, want cover_blob_id", indexColumn)
	}
	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal mode is %q, want wal", journalMode)
	}
	var foreignKeys bool
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if !foreignKeys {
		t.Fatal("foreign key enforcement is off")
	}

	const listenerUUID = "32bae4ec-bd01-45e0-8d55-70fb8c7039ef"
	if _, err := db.ExecContext(ctx, `INSERT INTO listeners (navidrome_username, listener_uuid) VALUES ('sam', ?)`, listenerUUID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Errorf("close reopened storage: %v", err)
		}
	})
	if err := migrator.Up(ctx, logger, reopened); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := reopened.QueryRowContext(ctx, `SELECT listener_uuid FROM listeners WHERE navidrome_username = 'sam'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != listenerUUID {
		t.Fatalf("listener UUID after reopening is %q, want %q", got, listenerUUID)
	}
}

func TestUpgradePreservesSnapshot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "wrapped.sqlite")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxIdleConns(0)

	initial, err := os.ReadFile("migrations/00001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, fstest.MapFS{
		"00001_initial_schema.sql": {Data: initial},
	}, goose.WithSlog(logger))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}

	for _, query := range []string{
		`INSERT INTO listeners VALUES ('sam', '32bae4ec-bd01-45e0-8d55-70fb8c7039ef')`,
		`INSERT INTO reports VALUES ('32bae4ec-bd01-45e0-8d55-70fb8c7039ef', 2025, 1, 1760000000000, 'UTC', NULL, 3, 2, 1)`,
		`INSERT INTO report_months VALUES ('32bae4ec-bd01-45e0-8d55-70fb8c7039ef', 2025, 1, 3)`,
		`INSERT INTO blobs VALUES (zeroblob(32), 'image/png', x'010203')`,
		`INSERT INTO report_rankings VALUES ('32bae4ec-bd01-45e0-8d55-70fb8c7039ef', 2025, 'track', 1, 'Song', 'Artist', 2, zeroblob(32))`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrator.Up(ctx, logger, db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxIdleConns(0)
	if err := migrator.Up(ctx, logger, db); err != nil {
		t.Fatal(err)
	}

	var uuid, timezone, name, artist, mime, blob string
	var year, total, unique, unresolved, monthPlays, rankPlays int
	err = db.QueryRowContext(ctx, `SELECT l.listener_uuid, r.year, r.timezone, r.total_plays,
		r.unique_tracks, r.unresolved_plays, m.plays, k.name, k.artist_name, k.plays,
		b.mimetype, hex(b.blob) FROM listeners l JOIN reports r USING (listener_uuid)
		JOIN report_months m USING (listener_uuid, year)
		JOIN report_rankings k USING (listener_uuid, year) JOIN blobs b ON b.id = k.cover_blob_id
		WHERE l.navidrome_username = 'sam'`).Scan(&uuid, &year, &timezone, &total, &unique,
		&unresolved, &monthPlays, &name, &artist, &rankPlays, &mime, &blob)
	if err != nil {
		t.Fatal(err)
	}
	if uuid != "32bae4ec-bd01-45e0-8d55-70fb8c7039ef" || year != 2025 || timezone != "UTC" ||
		total != 3 || unique != 2 || unresolved != 1 || monthPlays != 3 || name != "Song" ||
		artist != "Artist" || rankPlays != 2 || mime != "image/png" || blob != "010203" {
		t.Fatal("snapshot changed during migration or reopening")
	}
	var legacyUnknown bool
	if err := db.QueryRowContext(ctx, `SELECT m.duration_ms IS NULL AND m.duration_known_plays IS NULL AND k.duration_ms IS NULL AND k.duration_known_plays IS NULL FROM report_months m JOIN report_rankings k USING (listener_uuid, year)`).Scan(&legacyUnknown); err != nil || !legacyUnknown {
		t.Fatalf("legacy duration must remain unknown: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO report_rankings (listener_uuid, year, kind, rank, name, artist_name, plays, cover_blob_id) VALUES (?, 2025, 'genre', 1, 'Jazz', NULL, 2, NULL)`, uuid); err != nil {
		t.Fatalf("insert genre after migration: %v", err)
	}
	var mode string
	var foreignKeys bool
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" || !foreignKeys {
		t.Fatalf("reopened database settings: journal_mode=%s foreign_keys=%t", mode, foreignKeys)
	}
}
