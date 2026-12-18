package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/storage"
)

func TestOpenSnapshotDoesNotWrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "snapshot #1.db")
	pool, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := pool.ExecContext(t.Context(), "CREATE TABLE reports (id INTEGER PRIMARY KEY); INSERT INTO reports VALUES (42)")
	if err := errors.Join(writeErr, pool.Close()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := storage.OpenSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshot.Close() }()
	var id int
	if err := snapshot.QueryRowContext(t.Context(), "SELECT id FROM reports").Scan(&id); err != nil || id != 42 {
		t.Fatalf("read snapshot = %d, %v", id, err)
	}
	if _, err := snapshot.ExecContext(t.Context(), "DELETE FROM reports"); err == nil {
		t.Fatal("snapshot accepted a write")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("snapshot created sidecars: %v, %v", entries, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !slices.Equal(before, after) {
		t.Fatalf("snapshot changed database contents: %v", err)
	}
}
