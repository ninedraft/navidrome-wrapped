package reports

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

//go:embed overview.html
var overviewHTML string

var overview = template.Must(template.New("overview").Parse(overviewHTML))

// Register adds the report routes for requests authenticated by the trusted proxy.
func Register(mux *http.ServeMux, pool *sql.DB, queries *db.Queries) {
	s := source{pool: pool, queries: queries}
	mux.HandleFunc("GET /wrapped/{listenerUUID}/{year}", s.serve("text/html; charset=utf-8", "", func(w io.Writer, data snapshot) error {
		return overview.Execute(w, data)
	}))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/report.json", s.serve("application/json", "report.json", func(w io.Writer, data snapshot) error {
		return json.MarshalWrite(w, data)
	}))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/report.csv", s.serve("text/csv; charset=utf-8", "report.csv", writeCSV))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/covers/{digest}", withReportKey(s.serveCover))
}

func withReportKey(serve func(http.ResponseWriter, *http.Request, db.GetReportParams)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		users := r.Header.Values("Remote-User")
		if len(users) != 1 || strings.TrimSpace(users[0]) == "" {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		year, err := strconv.ParseInt(r.PathValue("year"), 10, 64)
		if err != nil || year < 1 || year > 9999 {
			http.NotFound(w, r)
			return
		}
		rawUUID := r.PathValue("listenerUUID")
		listener, err := uuid.Parse(rawUUID)
		if err != nil || listener.String() != rawUUID {
			http.NotFound(w, r)
			return
		}

		serve(w, r, db.GetReportParams{ListenerUUID: rawUUID, Year: year, NavidromeUsername: users[0]})
	}
}

func (s source) serveCover(w http.ResponseWriter, r *http.Request, key db.GetReportParams) {
	digest := r.PathValue("digest")
	if len(digest) != hex.EncodedLen(sha256.Size) || digest != strings.ToLower(digest) {
		http.NotFound(w, r)
		return
	}
	id, err := hex.DecodeString(digest)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	ctx := r.Context()
	cover, err := s.queries.GetReportCover(ctx, db.GetReportCoverParams{
		ID:                id,
		ListenerUUID:      key.ListenerUUID,
		Year:              key.Year,
		NavidromeUsername: key.NavidromeUsername,
	})
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "load report cover", "error", err)
		http.Error(w, "could not load report cover", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", cover.Mimetype)
	if _, err := w.Write(cover.Blob); err != nil {
		slog.ErrorContext(ctx, "write report cover", "error", err)
	}
}

func (s source) serve(contentType, filename string, render func(io.Writer, snapshot) error) http.HandlerFunc {
	return withReportKey(func(w http.ResponseWriter, r *http.Request, key db.GetReportParams) {
		ctx := r.Context()
		data, err := s.load(ctx, key)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "load report", "error", err)
			http.Error(w, "could not load report", http.StatusInternalServerError)
			return
		}

		var body bytes.Buffer
		if err := render(&body, data); err != nil {
			slog.ErrorContext(ctx, "render report", "error", err)
			http.Error(w, "could not render report", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if filename != "" {
			w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		}
		if _, err := body.WriteTo(w); err != nil {
			slog.ErrorContext(ctx, "write report response", "error", err)
		}
	})
}
