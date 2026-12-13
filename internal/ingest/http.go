package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
)

// Register adds the authenticated report upload route to mux.
func Register(mux *http.ServeMux, pool *sql.DB, token []byte, now func() time.Time) {
	tokenHash := sha256.Sum256(token)
	mux.HandleFunc("POST /api/v1/reports", func(w http.ResponseWriter, r *http.Request) {
		scheme, credential, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		credential = strings.TrimLeft(credential, " ")
		credentialHash := sha256.Sum256([]byte(credential))
		if !strings.EqualFold(scheme, "Bearer") || credential == "" ||
			subtle.ConstantTimeCompare(credentialHash[:], tokenHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "invalid bearer token", http.StatusUnauthorized)
			return
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}

		body := http.MaxBytesReader(w, r.Body, protocol.MaxUploadBytes)
		data, err := io.ReadAll(body)
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "report exceeds 8 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		var upload reportUpload
		if err != nil || json.Unmarshal(data, &upload, json.RejectUnknownMembers(true)) != nil {
			http.Error(w, "expected one valid report JSON object", http.StatusBadRequest)
			return
		}
		if err := upload.validate(now()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := upload.save(r.Context(), pool); err != nil {
			slog.ErrorContext(r.Context(), "save uploaded report", "error", err)
			http.Error(w, "could not save report", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
