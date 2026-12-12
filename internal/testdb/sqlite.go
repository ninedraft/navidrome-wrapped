// Package testdb provides isolated databases for integration tests.
package testdb

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
)

// Open returns a migrated SQLite database and closes it during test cleanup.
func Open(t *testing.T) *sql.DB {
	t.Helper()

	pool, err := storage.Open(filepath.Join(t.TempDir(), "wrapped.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close storage: %v", err)
		}
	})
	if err := migrator.Up(t.Context(), slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
