package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"
	_ "time/tzdata" // Minimal service images may lack system zoneinfo files.

	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

const statusBadConfiguration = 2

func run() (int, error) {
	path := os.Getenv("WRAPPED_DB_PATH")
	if path == "" {
		return statusBadConfiguration, errors.New("WRAPPED_DB_PATH is required")
	}
	tokenPath := os.Getenv("WRAPPED_INGEST_TOKEN_FILE")
	if tokenPath == "" {
		return statusBadConfiguration, errors.New("WRAPPED_INGEST_TOKEN_FILE is required")
	}
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		return statusBadConfiguration, fmt.Errorf("read WRAPPED_INGEST_TOKEN_FILE: %w", err)
	}
	token = bytes.TrimSpace(token)
	if len(token) == 0 || bytes.ContainsAny(token, "\r\n") {
		return statusBadConfiguration, errors.New("WRAPPED_INGEST_TOKEN_FILE must contain a nonempty single-line token")
	}

	pool, err := storage.Open(path)
	if err != nil {
		return 1, err
	}
	defer func() {
		if err := pool.Close(); err != nil {
			slog.Error("close storage", "path", path, "error", err)
		}
	}()
	ctx := context.Background()
	if err := migrator.Up(ctx, slog.Default(), pool); err != nil {
		return 1, fmt.Errorf("initialize storage at %q: %w", path, err)
	}
	queries, err := db.Prepare(ctx, pool)
	if err != nil {
		return 1, fmt.Errorf("prepare report queries: %w", err)
	}
	defer func() {
		if err := queries.Close(); err != nil {
			slog.Error("close report queries", "error", err)
		}
	}()

	mux := http.NewServeMux()
	ingest.Register(mux, pool, token, time.Now)
	reports.Register(mux, pool, queries)
	server := http.Server{
		Addr:              cmp.Or(os.Getenv("WRAPPED_ADDR"), "127.0.0.1:8080"),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil {
		return 1, fmt.Errorf("serve HTTP on %s: %w", server.Addr, err)
	}
	return 0, nil
}

func main() {
	status, err := run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR: %v\n", err)
		status = cmp.Or(status, 1)
	}

	if status != 0 {
		os.Exit(status)
	}
}
