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
	// runListeners sets the process umask.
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
