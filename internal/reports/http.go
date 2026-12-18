package reports

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

// Register adds the listener's entry page and private report routes.
func Register(mux *http.ServeMux, pool *sql.DB, queries *db.Queries, identity *auth.Auth) {
	s := source{pool: pool, queries: queries, identity: identity}
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /wrapped/{listenerUUID}/{year}", s.withReportKey(true, s.servePage))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/report.json", s.withReportKey(false, s.serve("application/json", "report.json", func(w io.Writer, data snapshot) error {
		return json.MarshalWrite(w, data)
	})))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/report.csv", s.withReportKey(false, s.serve("text/csv; charset=utf-8", "report.csv", writeCSV)))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/report.zip", s.withReportKey(false, s.serve("application/zip", "report.zip", writeCSVZip)))
	mux.HandleFunc("GET /api/v1/reports/{listenerUUID}/{year}/covers/{digest}", s.withReportKey(false, s.serveCover))
}

func privateHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (s source) home(w http.ResponseWriter, r *http.Request) {
	privateHeaders(w)
	username := s.identity.Username(r)
	if username == "" {
		if s.identity.UsesSessions() {
			auth.SignIn(w, r)
		} else {
			http.Error(w, "authentication required", http.StatusUnauthorized)
		}
		return
	}
	years, err := s.queries.ListReportYears(r.Context(), username)
	if err != nil {
		slog.ErrorContext(r.Context(), "list report years", "error", err)
		http.Error(w, "could not load report years", http.StatusInternalServerError)
		return
	}
	if len(years) == 0 {
		s.identity.NoReport(w)
		return
	}
	report := years[0]
	if requested := r.URL.Query().Get("year"); requested != "" {
		index := slices.IndexFunc(years, func(row db.ListReportYearsRow) bool {
			return strconv.FormatInt(row.Year, 10) == requested
		})
		if index == -1 {
			http.NotFound(w, r)
			return
		}
		report = years[index]
	}
	http.Redirect(w, r, "/wrapped/"+report.ListenerUUID+"/"+strconv.FormatInt(report.Year, 10), http.StatusFound)
}

func (s source) withReportKey(page bool, serve func(http.ResponseWriter, *http.Request, db.GetReportParams)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		privateHeaders(w)
		username := s.identity.Username(r)
		if username == "" {
			if page && s.identity.UsesSessions() {
				http.Redirect(w, r, "/?next="+url.QueryEscape(r.URL.Path), http.StatusFound)
				return
			}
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

		serve(w, r, db.GetReportParams{ListenerUUID: rawUUID, Year: year, NavidromeUsername: username})
	}
}

func (s source) servePage(w http.ResponseWriter, r *http.Request, key db.GetReportParams) {
	w.Header().Set("Referrer-Policy", "same-origin")
	// The inline hashes cover overview.html. Chart fills use style attributes, and PNG export fetches covers and decodes data images.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; "+
		"script-src 'sha256-ZIurggLD2aLRifBMYawQFLQMJ3ViKSo4jWO/fw5Vyeg='; "+
		"style-src 'sha256-jEDEEloQG3NU4RtWM9y6nHzXLYG+bNMARaJ0GTyQG3s='; style-src-attr 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")
	s.serve("text/html; charset=utf-8", "", func(w io.Writer, data snapshot) error {
		years, err := s.queries.ListReportYears(r.Context(), key.NavidromeUsername)
		if err != nil {
			return err
		}
		return overview.Execute(w, struct {
			snapshot
			Years   []db.ListReportYearsRow
			SignOut bool
			Period  overviewPeriod
		}{data, years, s.identity.UsesSessions(), overviewPeriodFor(data)})
	})(w, r, key)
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

func (s source) serve(contentType, filename string, render func(io.Writer, snapshot) error) func(http.ResponseWriter, *http.Request, db.GetReportParams) {
	return func(w http.ResponseWriter, r *http.Request, key db.GetReportParams) {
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
	}
}
