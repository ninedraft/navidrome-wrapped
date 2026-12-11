package migrator_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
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
