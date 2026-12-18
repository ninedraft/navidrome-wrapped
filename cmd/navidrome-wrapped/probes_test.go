package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
)

func TestOperatorProbes(t *testing.T) {
	t.Parallel()
	pool, err := storage.Open(filepath.Join(t.TempDir(), "wrapped.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	handler := probeHandler(pool)
	check := func(t *testing.T, path string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if w.Code != status || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s returned %d, body %q, cache control %q; want %d with an empty body and no-store",
				path, w.Code, w.Body.String(), w.Header().Get("Cache-Control"), status)
		}
	}

	check(t, "/readyz", http.StatusServiceUnavailable)
	if err := migrator.Up(t.Context(), slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	check(t, "/readyz", http.StatusOK)
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	check(t, "/readyz", http.StatusServiceUnavailable)
	check(t, "/healthz", http.StatusOK)
}
