package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
)

// Register adds the authenticated report upload route to mux.
func Register(mux *http.ServeMux, pool *sql.DB, token []byte, now func() time.Time) {
	tokenHash := sha256.Sum256(token)
	mux.HandleFunc("POST /api/v1/reports", func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		ctx := r.Context()
		reject := func(stage, message string, status int) {
			slog.WarnContext(ctx, "report ingest rejected", "stage", stage, "status", status,
				"duration_ms", time.Since(started).Milliseconds())
			http.Error(w, message, status)
		}
		scheme, credential, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		credential = strings.TrimLeft(credential, " ")
		credentialHash := sha256.Sum256([]byte(credential))
		if !strings.EqualFold(scheme, "Bearer") || credential == "" ||
			subtle.ConstantTimeCompare(credentialHash[:], tokenHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			reject("authenticate", "invalid bearer token", http.StatusUnauthorized)
			return
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			reject("content_type", "expected application/json", http.StatusUnsupportedMediaType)
			return
		}

		body := http.MaxBytesReader(w, r.Body, protocol.MaxUploadBytes)
		data, err := io.ReadAll(body)
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			reject("read_body", "report exceeds 8 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			reject("read_body", "expected one valid report JSON object", http.StatusBadRequest)
			return
		}
		var upload reportUpload
		if upload.decode(data) != nil {
			reject("decode", "expected one valid report JSON object", http.StatusBadRequest)
			return
		}
		if err := upload.validate(now()); err != nil {
			reject("validate", err.Error(), http.StatusBadRequest)
			return
		}
		committed, err := upload.save(ctx, pool)
		if err != nil {
			// SQLite error strings may contain statement or trigger text.
			attrs := []any{"stage", "store", "status", http.StatusInternalServerError,
				"year", upload.Year, "duration_ms", time.Since(started).Milliseconds()}
			if sqliteErr, ok := errors.AsType[*sqlite3.Error](err); ok {
				attrs = append(attrs, "sqlite_code", int(sqliteErr.ExtendedCode()))
			}
			slog.ErrorContext(ctx, "report ingest failed", attrs...)
			http.Error(w, "could not save report", http.StatusInternalServerError)
			return
		}
		outcome := "unchanged"
		if committed {
			outcome = "committed"
		}
		slog.InfoContext(ctx, "report ingest accepted", "outcome", outcome, "status", http.StatusNoContent,
			"year", upload.Year, "duration_ms", time.Since(started).Milliseconds())
		w.WriteHeader(http.StatusNoContent)
	})
}
