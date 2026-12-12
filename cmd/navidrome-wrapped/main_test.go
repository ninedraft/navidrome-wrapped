package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRunRejectsInvalidIngestTokenFile(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
	}{
		{"empty", ""},
		{"whitespace", " \r\n"},
		{"embedded LF", "first\nsecond\n"},
		{"embedded CRLF", "first\r\nsecond\r\n"},
		{"embedded CR", "first\rsecond"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token")
			if err := os.WriteFile(tokenPath, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			dbPath := filepath.Join(dir, "wrapped.db")
			t.Setenv("WRAPPED_INGEST_TOKEN_FILE", tokenPath)
			t.Setenv("WRAPPED_DB_PATH", dbPath)
			t.Setenv("WRAPPED_ADDR", "127.0.0.1:invalid")

			status, err := run()
			if status != statusBadConfiguration || err == nil || err.Error() != "WRAPPED_INGEST_TOKEN_FILE must contain a nonempty single-line token" {
				t.Fatalf("run() = (%d, %v), want a single-line token configuration error", status, err)
			}
			if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("database should not exist after invalid configuration: %v", err)
			}
		})
	}
}

func TestRunRejectsInvalidAuthConfiguration(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("fixture-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "wrapped.db")
	t.Setenv("WRAPPED_INGEST_TOKEN_FILE", tokenPath)
	t.Setenv("WRAPPED_DB_PATH", dbPath)
	for _, tc := range []struct {
		mode, url string
	}{
		{"", ""},
		{"navidrome", "http://navidrome.example"},
		{"navidrome", "https://name:secret@navidrome.example"},
		{"navidrome", "https://navidrome.example?x=y"},
		{"other", "https://navidrome.example"},
	} {
		t.Setenv("WRAPPED_AUTH_MODE", tc.mode)
		t.Setenv("WRAPPED_NAVIDROME_URL", tc.url)
		if status, err := run(); status != statusBadConfiguration || err == nil {
			t.Fatalf("run() with auth mode %q returned (%d, %v)", tc.mode, status, err)
		}
	}
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("database should not exist after invalid configuration: %v", err)
	}
}
