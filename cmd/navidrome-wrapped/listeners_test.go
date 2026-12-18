package main

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

func TestListenerMaintenance(t *testing.T) {
	ctx := t.Context()
	path, pool := openListenerMaintenanceDB(t)
	const (
		alice = "32bae4ec-bd01-45e0-8d55-70fb8c7039ef"
		bob   = "12bae4ec-bd01-45e0-8d55-70fb8c7039ef"
		newID = "62bae4ec-bd01-45e0-8d55-70fb8c7039ef"
	)
	q := db.New(pool)
	for _, identity := range []db.InsertListenerParams{
		{NavidromeUsername: "Alice", ListenerUUID: alice},
		{NavidromeUsername: "Bob", ListenerUUID: bob},
	} {
		if err := q.InsertListener(ctx, identity); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.UpsertReport(ctx, db.UpsertReportParams{
		ListenerUUID: alice, Year: 2025, SchemaVersion: 1, Timezone: "UTC",
	}); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) error {
		return runListeners(ctx, path, append([]string{"--offline"}, args...), io.Discard)
	}
	for _, args := range [][]string{
		{"rename", alice, "bOB"},
		{"rename", alice, "bad\x00name"},
		{"rename", "not-a-uuid", "valid"},
		{"detach", newID},
	} {
		if err := command(args...); err == nil {
			t.Fatalf("command %q succeeded", args)
		}
	}
	if err := runListeners(ctx, path, []string{"detach", alice}, io.Discard); err == nil {
		t.Fatal("detach succeeded without --offline")
	}
	assertList := func(want string) {
		t.Helper()
		var out bytes.Buffer
		if err := runListeners(ctx, path, []string{"--offline", "list"}, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want+"\n") {
			t.Fatalf("list = %q, want row %q", out.String(), want)
		}
	}
	assertList(alice + "\t\"Alice\"\t1")
	if err := command("rename", alice, "ALICE"); err != nil {
		t.Fatal(err)
	}
	assertList(alice + "\t\"ALICE\"\t1")
	key := db.GetReportParams{ListenerUUID: alice, Year: 2025, NavidromeUsername: "alice"}
	if _, err := q.GetReport(ctx, key); err != nil {
		t.Fatalf("renamed listener lost report access: %v", err)
	}
	if err := command("detach", alice); err != nil {
		t.Fatal(err)
	}
	assertList(alice + "\t(detached)\t1")
	if err := q.InsertListener(ctx, db.InsertListenerParams{NavidromeUsername: "alice", ListenerUUID: newID}); err != nil {
		t.Fatal(err)
	}
	assertList(newID + "\t\"alice\"\t0")
	if _, err := q.GetReport(ctx, key); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("reused username can read detached report or query failed: %v", err)
	}
}

func openListenerMaintenanceDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	// PreparePrivateState sets the process umask.
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "wrapped.sqlite")
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := storage.PreparePrivateState(path); err != nil {
		t.Fatal(err)
	}
	pool, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := migrator.Up(ctx, slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	return path, pool
}

func TestDeleteListenerReports(t *testing.T) {
	ctx := t.Context()
	path, pool := openListenerMaintenanceDB(t)
	const (
		alice = "32bae4ec-bd01-45e0-8d55-70fb8c7039ef"
		bob   = "12bae4ec-bd01-45e0-8d55-70fb8c7039ef"
	)
	q := db.New(pool)
	for username, id := range map[string]string{"alice": alice, "bob": bob} {
		if err := q.InsertListener(ctx, db.InsertListenerParams{NavidromeUsername: username, ListenerUUID: id}); err != nil {
			t.Fatal(err)
		}
	}
	private, shared := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	for _, cover := range [][]byte{private, shared} {
		if err := q.InsertCoverBlob(ctx, db.InsertCoverBlobParams{ID: cover, Mimetype: "image/png", Blob: cover}); err != nil {
			t.Fatal(err)
		}
	}
	for _, report := range []struct {
		id    string
		year  int64
		cover []byte
	}{{alice, 2024, private}, {alice, 2025, shared}, {bob, 2024, shared}} {
		if _, err := q.UpsertReport(ctx, db.UpsertReportParams{
			ListenerUUID: report.id, Year: report.year, SchemaVersion: 1, Timezone: "UTC",
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.InsertReportMonth(ctx, db.InsertReportMonthParams{
			ListenerUUID: report.id, Year: report.year, Month: 1, Plays: 1,
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.InsertReportRanking(ctx, db.InsertReportRankingParams{
			ListenerUUID: report.id, Year: report.year, Kind: "track", Rank: 1, Name: "Song", Plays: 1, CoverBlobID: report.cover,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	command := func(args ...string) error {
		out.Reset()
		return runListeners(ctx, path, append([]string{"--offline", "delete-reports", alice}, args...), &out)
	}
	assertCount := func(want int, query string, args ...any) {
		t.Helper()
		var got int
		if err := pool.QueryRowContext(ctx, query, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("count for %q = %d, want %d (error %v)", query, got, want, err)
		}
	}
	if err := command("all"); err == nil {
		t.Fatal("deletion succeeded without confirmation")
	}
	if err := command("all", "--dry-run"); err != nil || !strings.Contains(out.String(), "[2024 2025]") {
		t.Fatalf("dry run = %q, error %v", out.String(), err)
	}
	const reportCount = "SELECT count(*) FROM reports WHERE listener_uuid = ?"
	assertCount(2, reportCount, alice)
	if _, err := pool.ExecContext(ctx, `CREATE TRIGGER reject_report_delete BEFORE DELETE ON reports
		WHEN OLD.year = 2025 BEGIN SELECT RAISE(ABORT, 'test rejection'); END`); err != nil {
		t.Fatal(err)
	}
	if err := command("all", "--confirm"); err == nil {
		t.Fatal("deletion succeeded despite trigger")
	}
	assertCount(2, reportCount, alice)
	assertCount(2, "SELECT count(*) FROM report_rankings WHERE listener_uuid = ?", alice)
	assertCount(2, "SELECT count(*) FROM blobs")
	if _, err := pool.ExecContext(ctx, "DROP TRIGGER reject_report_delete"); err != nil {
		t.Fatal(err)
	}
	if err := command("2024", "--confirm"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetReport(ctx, db.GetReportParams{ListenerUUID: alice, Year: 2024, NavidromeUsername: "alice"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted report lookup returned %v", err)
	}
	assertCount(1, reportCount, alice)
	assertCount(0, "SELECT count(*) FROM report_months WHERE listener_uuid = ? AND year = 2024", alice)
	assertCount(0, "SELECT count(*) FROM blobs WHERE id = ?", private)
	if err := command("all", "--confirm"); err != nil {
		t.Fatal(err)
	}
	assertCount(0, reportCount, alice)
	assertCount(1, reportCount, bob)
	if _, err := q.GetReportCover(ctx, db.GetReportCoverParams{ID: shared, ListenerUUID: bob, Year: 2024, NavidromeUsername: "bob"}); err != nil {
		t.Fatalf("other listener lost shared cover: %v", err)
	}
}

func TestListenerMaintenanceRequiresExistingDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "missing.sqlite")
	if err := runListeners(t.Context(), path, []string{"--offline", "list"}, io.Discard); err == nil {
		t.Fatal("listing succeeded with missing database")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command created a database or stat failed: %v", err)
	}
}
