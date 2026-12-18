package ingest_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
)

const validUpload = `{
  "navidrome_username":"sam", "schema_version":1, "year":2026, "generated_at":"2026-12-01T04:00:00Z",
  "report":{
    "timezone":"Asia/Nicosia", "first_play":"2026-01-03T19:00:00Z",
    "total_plays":4, "unique_tracks":3, "unresolved_plays":1,
    "monthly_plays":[4,0,0,0,0,0,0,0,0,0,0,0],
    "top_tracks":[{"name":"First","artist_name":"Artist","plays":2},{"name":"Second","plays":1}],
    "top_artists":[{"name":"Artist","plays":3}],
    "top_albums":[{"name":"Album","artist_name":"Artist","plays":3,"cover_base64":"AA=="}]
  }
}`

const emptyUpload = `{
  "navidrome_username":"SAM", "schema_version":1, "year":2026, "generated_at":"2026-12-01T04:00:00.001Z",
  "report":{
    "timezone":"UTC", "first_play":null,
    "total_plays":0, "unique_tracks":0, "unresolved_plays":0,
    "monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],
    "top_tracks":[], "top_artists":[], "top_albums":[]
  }
}`

const authorization = "Bearer test-token"

func newUploadRoute(t *testing.T) (*http.ServeMux, *sql.DB) {
	t.Helper()
	pool := testdb.Open(t)
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"), func() time.Time {
		return time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	})
	return mux, pool
}

func post(ctx context.Context, route http.Handler, body, auth, mediaType string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/reports", strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if mediaType != "" {
		req.Header.Set("Content-Type", mediaType)
	}
	response := httptest.NewRecorder()
	route.ServeHTTP(response, req)
	return response
}

func TestUploadDiagnostics(t *testing.T) {
	// This test temporarily replaces the process-wide logger.
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	route, pool := newUploadRoute(t)
	body := strings.ReplaceAll(validUpload, "sam", "fixture-listener")
	body = strings.ReplaceAll(body, "First", "fixture-track")
	for _, tt := range []struct {
		body, auth string
		status     int
		wantLog    string
	}{
		{body, authorization, http.StatusNoContent, "outcome=committed"},
		{body, authorization, http.StatusNoContent, "outcome=unchanged"},
		{body, "Bearer fixture-password", http.StatusUnauthorized, "stage=authenticate status=401"},
		{`{"fixture-payload":`, authorization, http.StatusBadRequest, "stage=decode status=400"},
	} {
		logs.Reset()
		if got := post(t.Context(), route, tt.body, tt.auth, "application/json").Code; got != tt.status {
			t.Fatalf("status = %d, want %d", got, tt.status)
		}
		if !strings.Contains(logs.String(), tt.wantLog) || !strings.Contains(logs.String(), "duration_ms=") {
			t.Fatalf("expected %q and elapsed time in %q", tt.wantLog, logs.String())
		}
		if strings.Contains(logs.String(), "fixture-") || strings.Contains(logs.String(), "test-token") {
			t.Fatal("ingest diagnostic exposed fixture data")
		}
		t.Log(strings.TrimSpace(logs.String()))
	}

	if _, err := pool.ExecContext(t.Context(), `CREATE TRIGGER reject_update BEFORE UPDATE ON reports
		BEGIN SELECT RAISE(ABORT, 'fixture-storage-secret'); END`); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	newer := strings.Replace(body, "04:00:00Z", "04:00:01Z", 1)
	if got := post(t.Context(), route, newer, authorization, "application/json").Code; got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", got)
	}
	if strings.Contains(logs.String(), "fixture-") || strings.Contains(logs.String(), "test-token") {
		t.Fatal("storage diagnostic exposed fixture data")
	}
	if !strings.Contains(logs.String(), "stage=store status=500") || !strings.Contains(logs.String(), "sqlite_code=1811") {
		t.Fatalf("expected a storage failure diagnostic, got %q", logs.String())
	}
	t.Log(strings.TrimSpace(logs.String()))
}

func TestUploadHTTPValidation(t *testing.T) {
	t.Parallel()

	route, pool := newUploadRoute(t)
	rejected := post(t.Context(), route, validUpload, "", "application/json")
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized new listener got %d", rejected.Code)
	}
	if _, err := db.New(pool).GetListenerUUID(t.Context(), "sam"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rejected upload created a listener: %v", err)
	}
	response := post(t.Context(), route, validUpload, authorization, "application/json")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("seed upload got %d: %s", response.Code, response.Body)
	}
	q := db.New(pool)
	initial := readSnapshot(t, q, 2026)
	for _, tc := range []struct {
		name, auth, mediaType, body string
		status                      int
	}{
		{"missing authorization", "", "application/json", emptyUpload, http.StatusUnauthorized},
		{"wrong token", "Bearer another-token", "application/json", emptyUpload, http.StatusUnauthorized},
		{"wrong scheme", "Basic test-token", "application/json", emptyUpload, http.StatusUnauthorized},
		{"missing content type", authorization, "", emptyUpload, http.StatusUnsupportedMediaType},
		{"wrong content type", authorization, "text/plain", emptyUpload, http.StatusUnsupportedMediaType},
		{"malformed JSON", authorization, "application/json", `{"report":`, http.StatusBadRequest},
		{"null", authorization, "application/json", `null`, http.StatusBadRequest},
		{"array", authorization, "application/json", `[]`, http.StatusBadRequest},
		{"two objects", authorization, "application/json", emptyUpload + emptyUpload, http.StatusBadRequest},
		{"trailing data", authorization, "application/json", emptyUpload + "!", http.StatusBadRequest},
		{"unknown member", authorization, "application/json", strings.Replace(emptyUpload, `"year":2026`, `"year":2026,"unexpected":true`, 1), http.StatusBadRequest},
		{"over size limit", authorization, "application/json", emptyUpload + strings.Repeat(" ", (8<<20)+1-len(emptyUpload)), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := post(t.Context(), route, tc.body, tc.auth, tc.mediaType)
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body)
			}
			if tc.status == http.StatusUnauthorized && response.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("missing Bearer authentication challenge")
			}
			if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
				t.Fatalf("rejected upload changed the snapshot: %+v", got)
			}
		})
	}
	body := emptyUpload + strings.Repeat(" ", (8<<20)-len(emptyUpload))
	response = post(t.Context(), route, body, "bearer test-token", "application/json; charset=utf-8")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("at size limit got %d: %s", response.Code, response.Body)
	}
	if got := readSnapshot(t, q, 2026); got.report.GeneratedAtUnix != 1796097600001 || got.report.TotalPlays != 0 || len(got.rankings) != 0 {
		t.Fatalf("at size limit failed to replace the snapshot: %+v", got)
	}
}

func TestUploadSnapshotValidation(t *testing.T) {
	t.Parallel()

	route, pool := newUploadRoute(t)
	if response := post(t.Context(), route, validUpload, authorization, "application/json"); response.Code != http.StatusNoContent {
		t.Fatalf("seed upload got %d: %s", response.Code, response.Body)
	}
	q := db.New(pool)
	nicosiaWinter := time.FixedZone("EET", 2*60*60)
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, nicosiaWinter)
	cutoff := time.Date(2026, time.December, 1, 0, 0, 0, 0, nicosiaWinter)
	const firstPlay = `"2026-01-03T19:00:00Z"`
	const generatedAt = `"2026-12-01T04:00:00Z"`
	for _, tc := range []struct {
		name, old, replacement string
		status                 int
	}{
		{"expected report", "", "", http.StatusNoContent},
		{"January start", firstPlay, strconv.Quote(start.Format(time.RFC3339Nano)), http.StatusNoContent},
		{"before January start", firstPlay, strconv.Quote(start.Add(-time.Millisecond).Format(time.RFC3339Nano)), http.StatusBadRequest},
		{"December cutoff", firstPlay, strconv.Quote(cutoff.Format(time.RFC3339Nano)), http.StatusBadRequest},
		{"before rounded collection start", generatedAt, `"2026-01-03T19:00:01.999Z"`, http.StatusNoContent},
		{"at rounded collection start", generatedAt, `"2026-01-03T19:00:00.999Z"`, http.StatusBadRequest},
		{"unknown timezone", "Asia/Nicosia", "Time/Zone", http.StatusBadRequest},
		{"process timezone", "Asia/Nicosia", "Local", http.StatusBadRequest},
		{"bad schema", `"schema_version":1`, `"schema_version":2`, http.StatusBadRequest},
		{"bad year", `"year":2026`, `"year":10000`, http.StatusBadRequest},
		{"zero year", `"year":2026`, `"year":0`, http.StatusBadRequest},
		{"future skew boundary", generatedAt, `"2026-12-01T12:05:00Z"`, http.StatusNoContent},
		{"beyond future skew boundary", generatedAt, `"2026-12-01T12:05:00.001Z"`, http.StatusBadRequest},
		{"out of range generation", generatedAt, `"9999-12-31T23:59:59.999-01:00"`, http.StatusBadRequest},
		{"missing generation", `"generated_at":` + generatedAt + ",", "", http.StatusBadRequest},
		{"null generation", generatedAt, "null", http.StatusBadRequest},
		{"numeric generation", generatedAt, "1796097600000", http.StatusBadRequest},
		{"submillisecond generation", generatedAt, `"2026-12-01T04:00:00.001001Z"`, http.StatusBadRequest},
		{"missing first play", `"first_play":` + firstPlay + ",", "", http.StatusBadRequest},
		{"null first play", firstPlay, "null", http.StatusNoContent},
		{"numeric first play", firstPlay, "1767466800000", http.StatusBadRequest},
		{"malformed first play", firstPlay, `"2026-01-03"`, http.StatusBadRequest},
		{"submillisecond first play", firstPlay, `"2026-01-03T19:00:00.001001Z"`, http.StatusBadRequest},
		{"blank username", `"sam"`, `"  "`, http.StatusBadRequest},
		{"unknown key", `"year":2026`, `"year":2026,"listener_uuid":"id"`, http.StatusBadRequest},
		{"duplicate key", `"year":2026`, `"year":2026,"year":2026`, http.StatusBadRequest},
		{"missing unique tracks", `"unique_tracks":3,`, "", http.StatusBadRequest},
		{"null unique tracks", `"unique_tracks":3`, `"unique_tracks":null`, http.StatusBadRequest},
		{"missing total plays", `"total_plays":4,`, "", http.StatusBadRequest},
		{"null total plays", `"total_plays":4`, `"total_plays":null`, http.StatusBadRequest},
		{"negative total plays", `"total_plays":4`, `"total_plays":-1`, http.StatusBadRequest},
		{"missing unresolved plays", `"unresolved_plays":1,`, "", http.StatusBadRequest},
		{"null unresolved plays", `"unresolved_plays":1`, `"unresolved_plays":null`, http.StatusBadRequest},
		{"too many unique tracks", `"unique_tracks":3`, `"unique_tracks":5`, http.StatusBadRequest},
		{"negative unresolved plays", `"unresolved_plays":1`, `"unresolved_plays":-1`, http.StatusBadRequest},
		{"too many unresolved plays", `"unresolved_plays":1`, `"unresolved_plays":5`, http.StatusBadRequest},
		{"wrong month count", "[4,0,0,0,0,0,0,0,0,0,0,0]", "[4]", http.StatusBadRequest},
		{"wrong month total", "[4,0,0,0", "[3,0,0,0", http.StatusBadRequest},
		{"overflowing month total", "[4,0,0,0", "[4,9223372036854775807,0,0", http.StatusBadRequest},
		{"null month", "[4,0,0,0", "[4,null,0,0", http.StatusBadRequest},
		{"negative month", "[4,0,0,0", "[5,-1,0,0", http.StatusBadRequest},
		{"nonzero December", "[4,0,0,0,0,0,0,0,0,0,0,0]", "[3,0,0,0,0,0,0,0,0,0,0,1]", http.StatusBadRequest},
		{"unresolved plays in ranking", `"unresolved_plays":1`, `"unresolved_plays":2`, http.StatusBadRequest},
		{"ascending ranks", `"plays":2},{"name":"Second","plays":1`, `"plays":1},{"name":"Second","plays":2`, http.StatusBadRequest},
		{"zero plays in entry", `"name":"Second","plays":1`, `"name":"Second","plays":0`, http.StatusBadRequest},
		{"missing entry name", `"name":"Second",`, "", http.StatusBadRequest},
		{"null entry name", `"name":"Second"`, `"name":null`, http.StatusBadRequest},
		{"negative plays in entry", `"name":"Second","plays":1`, `"name":"Second","plays":-1`, http.StatusBadRequest},
		{"null ranking entry", `{"name":"Second","plays":1}`, "null", http.StatusBadRequest},
		{"null ranking", `[{"name":"Artist","plays":3}]`, "null", http.StatusBadRequest},
		{"too many entries", `{"name":"Artist","plays":3}`, strings.Repeat(`{"name":"Artist","plays":1},`, 20) + `{"name":"Artist","plays":1}`, http.StatusBadRequest},
		{"artist credit on artist", `"name":"Artist","plays":3`, `"name":"Artist","artist_name":"Artist","plays":3`, http.StatusBadRequest},
		{"cover on artist", `"name":"Artist","plays":3`, `"name":"Artist","cover_base64":"AA==","plays":3`, http.StatusBadRequest},
		{"genre count exceeds resolved plays", `"top_albums":`, `"top_genres":[{"name":"Rock","plays":4}],"top_albums":`, http.StatusBadRequest},
		{"duplicate genre", `"top_albums":`, `"top_genres":[{"name":"Rock","plays":2},{"name":" rock ","plays":1}],"top_albums":`, http.StatusBadRequest},
		{"blank genre", `"top_albums":`, `"top_genres":[{"name":" ","plays":1}],"top_albums":`, http.StatusBadRequest},
		{"cover on genre", `"top_albums":`, `"top_genres":[{"name":"Rock","plays":1,"cover_base64":"AA=="}],"top_albums":`, http.StatusBadRequest},
		{"null artist credit", `"artist_name":"Artist"`, `"artist_name":null`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(validUpload, tc.old) {
				t.Fatalf("fixture does not contain %q", tc.old)
			}
			body := strings.Replace(validUpload, tc.old, tc.replacement, 1)
			before := readSnapshot(t, q, 2026)
			response := post(t.Context(), route, body, authorization, "application/json")
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body)
			}
			if tc.status == http.StatusBadRequest {
				if after := readSnapshot(t, q, 2026); !reflect.DeepEqual(after, before) {
					t.Fatalf("invalid upload changed the snapshot: %+v", after)
				}
			}
		})
	}
}

func TestUploadSnapshotValidationMonthlyWindow(t *testing.T) {
	t.Parallel()

	const march = "[0,0,4,0,0,0,0,0,0,0,0,0]"
	const october = "[0,0,0,0,0,0,0,0,0,4,0,0]"
	const november = "[0,0,0,0,0,0,0,0,0,0,4,0]"
	for _, tc := range []struct {
		name, year, timezone, generatedAt, firstPlay, months string
		status                                               int
	}{
		{"future month with unknown first play", "2026", "Asia/Nicosia", "2026-03-01T04:00:00Z", "null", november, http.StatusBadRequest},
		{"first play in an earlier empty month", "2026", "Asia/Nicosia", "2026-12-01T04:00:01Z", `"2026-01-03T19:00:00Z"`, november, http.StatusBadRequest},
		{"first play after the earliest month with plays", "2026", "Asia/Nicosia", "2026-12-01T04:00:01Z", `"2026-11-03T19:00:00Z"`, "[1,0,0,0,0,0,0,0,0,0,3,0]", http.StatusBadRequest},
		{"exclusive local month start after rounding", "2026", "Asia/Nicosia", "2026-02-28T22:00:00.999Z", "null", march, http.StatusBadRequest},
		{"partial month with unknown first play", "2026", "Asia/Nicosia", "2026-02-28T22:00:01Z", "null", march, http.StatusNoContent},
		{"partial month with a known local first play", "2026", "Asia/Nicosia", "2026-02-28T22:00:01Z", `"2026-02-28T22:00:00Z"`, march, http.StatusNoContent},
		{"before the report year starts", "2026", "Asia/Nicosia", "2025-12-31T21:59:59Z", "null", march, http.StatusBadRequest},
		{"before December cutoff", "2026", "Asia/Nicosia", "2026-12-01T04:00:00Z", `"2026-11-30T21:59:59.999Z"`, november, http.StatusNoContent},
		{"historical backfill", "2025", "Asia/Nicosia", "2026-03-01T04:00:00Z", `"2025-11-30T21:59:59Z"`, november, http.StatusNoContent},
		{"skipped local midnight", "2000", "America/Asuncion", "2000-10-01T04:00:00Z", "null", october, http.StatusBadRequest},
		{"month already began before clock rolled back", "2009", "America/St_Johns", "2009-11-01T02:31:01Z", `"2009-11-01T02:30:00Z"`, november, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			route, pool := newUploadRoute(t)
			body := strings.NewReplacer(
				`"year":2026`, `"year":`+tc.year,
				`"2026-12-01T04:00:00Z"`, strconv.Quote(tc.generatedAt),
				"Asia/Nicosia", tc.timezone,
				`"2026-01-03T19:00:00Z"`, tc.firstPlay,
				"[4,0,0,0,0,0,0,0,0,0,0,0]", tc.months,
			).Replace(validUpload)
			q := db.New(pool)
			if tc.status == http.StatusBadRequest && tc.year == "2026" {
				response := post(t.Context(), route, validUpload, authorization, "application/json")
				if response.Code != http.StatusNoContent {
					t.Fatalf("seed upload got %d: %s", response.Code, response.Body)
				}
				initial := readSnapshot(t, q, 2026)
				defer func() {
					if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
						t.Fatalf("rejected upload changed the snapshot: %+v", got)
					}
				}()
			}
			response := post(t.Context(), route, body, authorization, "application/json")
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body)
			}
		})
	}
}

type snapshot struct {
	report   db.Report
	months   []db.ReportMonth
	rankings []db.ReportRanking
}

func readSnapshot(t *testing.T, q *db.Queries, year int64) snapshot {
	t.Helper()
	ctx := t.Context()
	id, err := q.GetListenerUUID(ctx, "sam")
	if err != nil {
		t.Fatal(err)
	}
	key := db.GetReportParams{ListenerUUID: id, Year: year, NavidromeUsername: "sam"}
	report, err := q.GetReport(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	months, err := q.ListReportMonths(ctx, db.ListReportMonthsParams(key))
	if err != nil {
		t.Fatal(err)
	}
	rankings, err := q.ListReportRankings(ctx, db.ListReportRankingsParams(key))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot{report: report, months: months, rankings: rankings}
}

func TestUploadCommitsWithInvalidCover(t *testing.T) {
	t.Parallel()

	// A valid lossless WebP with a width of 2049 pixels.
	const wideWebP = "UklGRiAAAABXRUJQVlA4TBQAAAAvAAgAAAcQEf0PAAnh/3k1ov/pDw=="
	// A two-frame animated WebP.
	const animatedWebP = "UklGRoQAAABXRUJQVlA4WAoAAAACAAAAAQAAAAAAQU5JTQYAAAD/////AABBTk1GKAAAAAAAAAAAAAEAAAAAAGQAAAJWUDhMDwAAAC8BAAAABxD9j/4HIqL/AQBBTk1GKAAAAAAAAAAAAAEAAAAAAGQAAABWUDhMDwAAAC8BAAAAB9D/iP4HIqL/AQA="
	webp, err := os.ReadFile("testdata/lossy-resize.webp")
	if err != nil {
		t.Fatal(err)
	}
	atLimit := make([]byte, 1<<20)
	copy(atLimit, webp)
	for name, cover := range map[string]string{
		"malformed base64":     "#!",
		"corrupt image":        "AA==",
		"truncated WebP":       base64.StdEncoding.EncodeToString(webp[:30]),
		"animated WebP":        animatedWebP,
		"oversized WebP width": wideWebP,
		"1 MiB WebP":           base64.StdEncoding.EncodeToString(atLimit),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			route, pool := newUploadRoute(t)
			body := strings.Replace(validUpload, `"cover_base64":"AA=="`, `"cover_base64":`+strconv.Quote(cover), 1)
			response := post(t.Context(), route, body, authorization, "application/json")
			if response.Code != http.StatusNoContent {
				t.Fatalf("got %d, want %d: %s", response.Code, http.StatusNoContent, response.Body)
			}
			snapshot := readSnapshot(t, db.New(pool), 2026)
			if snapshot.report.TotalPlays != 4 || len(snapshot.rankings) != 4 || len(snapshot.rankings[0].CoverBlobID) != 0 {
				t.Fatal("expected the report and rankings to commit without a cover")
			}
		})
	}
}

func TestUploadCoverReplacement(t *testing.T) {
	t.Parallel()

	route, pool := newUploadRoute(t)
	makeCover := func(gray uint8) []byte {
		t.Helper()
		pixel := image.NewGray(image.Rect(0, 0, 1, 1))
		pixel.SetGray(0, 0, color.Gray{Y: gray})
		var data bytes.Buffer
		if err := png.Encode(&data, pixel); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	coverField := func(data []byte) string {
		return `"cover_base64":` + strconv.Quote(base64.StdEncoding.EncodeToString(data))
	}
	withAlbumCover := func(data []byte) string {
		return strings.Replace(validUpload, `"cover_base64":"AA=="`, coverField(data), 1)
	}
	checkUpload := func(body string, status int) {
		t.Helper()
		response := post(t.Context(), route, body, authorization, "application/json")
		if response.Code != status {
			t.Fatalf("got %d, want %d: %s", response.Code, status, response.Body)
		}
	}
	checkBlobCount := func(want int) {
		t.Helper()
		var count int
		if err := pool.QueryRowContext(t.Context(), "SELECT count(*) FROM blobs").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != want {
			t.Fatalf("found %d cover blobs, want %d", count, want)
		}
	}

	shared, orphan := makeCover(30), makeCover(60)
	body := strings.Replace(withAlbumCover(shared), `"name":"First",`, `"name":"First",`+
		coverField(append(bytes.Clone(shared), []byte("trailing data")...))+",", 1)
	body = strings.Replace(body, `"name":"Second",`, `"name":"Second",`+coverField(orphan)+",", 1)
	body = strings.Replace(body, `"top_tracks":`, `"monthly_duration_ms":[400000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":`, 1)
	body = strings.Replace(body, `"name":"First",`, `"name":"First","duration_ms":400000,"duration_known_plays":2,`, 1)
	checkUpload(body, http.StatusNoContent)
	checkBlobCount(2)
	q := db.New(pool)
	initial := readSnapshot(t, q, 2026)
	sharedID, orphanID := sha256.Sum256(shared), sha256.Sum256(orphan)
	for i, want := range [][]byte{sharedID[:], nil, sharedID[:], orphanID[:]} {
		if got := initial.rankings[i].CoverBlobID; !bytes.Equal(got, want) {
			t.Fatalf("ranking %d cover = %x, want %x", i, got, want)
		}
	}
	pastYear := strings.NewReplacer(`"year":2026`, `"year":2025`, `"2026-`, `"2025-`)
	checkUpload(pastYear.Replace(withAlbumCover(shared)), http.StatusNoContent)
	checkBlobCount(2)

	newCover := makeCover(90)
	newImageUpload := strings.Replace(withAlbumCover(newCover), `"top_tracks":`, `"monthly_duration_ms":[600000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[3,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":`, 1)
	newImageUpload = strings.Replace(newImageUpload, `"name":"Album",`, `"name":"Album","duration_ms":600000,"duration_known_plays":3,`, 1)
	if _, err := pool.ExecContext(t.Context(), `CREATE TRIGGER fail_listener_insert BEFORE INSERT ON listeners
		BEGIN SELECT RAISE(ABORT, 'unexpected write for stale upload'); END`); err != nil {
		t.Fatal(err)
	}
	checkUpload(strings.Replace(newImageUpload, `"sam"`, `"SAM"`, 1), http.StatusNoContent)
	checkUpload(strings.Replace(newImageUpload, "04:00:00Z", "03:59:59.999Z", 1), http.StatusNoContent)
	if _, err := pool.ExecContext(t.Context(), "DROP TRIGGER fail_listener_insert"); err != nil {
		t.Fatal(err)
	}
	checkBlobCount(2)
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
		t.Fatal("equal or stale upload changed the snapshot")
	}

	if _, err := pool.ExecContext(t.Context(), `CREATE TRIGGER fail_album BEFORE INSERT ON report_rankings
		WHEN NEW.kind = 'album' BEGIN SELECT RAISE(ABORT, 'forced write failure'); END`); err != nil {
		t.Fatal(err)
	}
	replacement := strings.Replace(newImageUpload, "04:00:00Z", "04:00:00.002Z", 1)
	checkUpload(replacement, http.StatusInternalServerError)
	checkBlobCount(2)
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
		t.Fatal("failed replacement changed the snapshot")
	}

	if _, err := pool.ExecContext(t.Context(), "DROP TRIGGER fail_album"); err != nil {
		t.Fatal(err)
	}
	checkUpload(replacement, http.StatusNoContent)
	checkBlobCount(2)
	latest := readSnapshot(t, q, 2026)
	if len(latest.rankings) != len(initial.rankings) {
		t.Fatalf("replacement has %d rankings, want %d", len(latest.rankings), len(initial.rankings))
	}
	if latest.report.ListenerUUID != initial.report.ListenerUUID || latest.months[0].DurationMs != (sql.NullInt64{Int64: 600000, Valid: true}) ||
		latest.months[0].DurationKnownPlays != (sql.NullInt64{Int64: 3, Valid: true}) ||
		latest.rankings[0].DurationMs != (sql.NullInt64{Int64: 600000, Valid: true}) ||
		latest.rankings[0].DurationKnownPlays != (sql.NullInt64{Int64: 3, Valid: true}) {
		t.Fatalf("replacement duration or listener identity incorrect: %+v", latest)
	}
	newID := sha256.Sum256(newCover)
	if got := latest.rankings[0].CoverBlobID; !bytes.Equal(got, newID[:]) {
		t.Fatalf("replacement album cover = %x, want %x", got, newID)
	}

	other := readSnapshot(t, q, 2025)
	blob, err := q.GetReportCover(t.Context(), db.GetReportCoverParams{
		ID: sharedID[:], ListenerUUID: other.report.ListenerUUID, Year: 2025, NavidromeUsername: "sam",
	})
	if err != nil || blob.Mimetype != "image/png" || !bytes.Equal(blob.Blob, shared) {
		t.Fatalf("shared cover after replacement: MIME %q, bytes %x, error %v", blob.Mimetype, blob.Blob, err)
	}

	// Replacing the other report removes the final reference to the shared cover.
	checkUpload(pastYear.Replace(replacement), http.StatusNoContent)
	checkBlobCount(1)
	var sharedCount int
	if err := pool.QueryRowContext(t.Context(), "SELECT count(*) FROM blobs WHERE id = ?", sharedID[:]).Scan(&sharedCount); err != nil {
		t.Fatal(err)
	}
	if sharedCount != 0 {
		t.Fatal("shared cover remains after its final reference was removed")
	}
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, latest) {
		t.Fatal("replacing the other report changed the latest snapshot")
	}
}

func TestUploadSnapshotReplacement(t *testing.T) {
	t.Parallel()

	route, pool := newUploadRoute(t)
	q := db.New(pool)
	checkUpload := func(body string, status int) {
		t.Helper()
		response := post(t.Context(), route, body, authorization, "application/json")
		if response.Code != status {
			t.Fatalf("got %d, want %d: %s", response.Code, status, response.Body)
		}
	}
	populated := strings.Replace(validUpload, "2026-01-03T19:00:00Z", "2026-01-03T19:00:00.123Z", 1)
	populated = strings.Replace(populated, `"top_albums":`, `"top_genres":[{"name":"Rock","plays":3},{"name":"Folk","plays":2}],"top_albums":`, 1)
	checkUpload(populated, http.StatusNoContent)
	initial := readSnapshot(t, q, 2026)
	id := initial.report.ListenerUUID
	if _, err := uuid.Parse(id); err != nil || len(id) != 36 || id[14] != '4' {
		t.Fatalf("listener UUID = %q, want UUIDv4", id)
	}
	if report := initial.report; report.GeneratedAtUnix != 1796097600000 || report.TotalPlays != 4 ||
		report.UnresolvedPlays != 1 || report.FirstPlayUnix != (sql.NullInt64{Int64: 1767466800123, Valid: true}) {
		t.Fatalf("unexpected initial report: %+v", report)
	}
	if len(initial.months) != 12 || initial.months[0].Plays != 4 || initial.months[11].Plays != 0 {
		t.Fatalf("unexpected initial months: %+v", initial.months)
	}
	if r := initial.rankings; len(r) != 6 || r[2].Kind != "genre" || r[2].Name != "Rock" || r[3].Name != "Folk" ||
		r[4].Name != "First" || r[4].Rank != 1 || r[4].ArtistName.String != "Artist" ||
		r[5].Name != "Second" || r[5].Rank != 2 || r[5].ArtistName.Valid {
		t.Fatalf("unexpected initial rankings: %+v", r)
	}

	overLimit := strings.Replace(emptyUpload, "04:00:00.001Z", "12:05:00.001Z", 1)
	checkUpload(overLimit, http.StatusBadRequest)
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
		t.Fatalf("out-of-bounds upload changed the snapshot: %+v", got)
	}

	checkUpload(populated, http.StatusNoContent)
	checkUpload(strings.Replace(emptyUpload, "2026-12-01T04:00:00.001Z", "2026-12-01T06:00:00+02:00", 1), http.StatusNoContent)
	checkUpload(strings.Replace(emptyUpload, "2026-12-01T04:00:00.001Z", "2026-12-01T03:59:59.999Z", 1), http.StatusNoContent)
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
		t.Fatalf("retry or stale upload changed the snapshot: %+v", got)
	}

	if _, err := pool.ExecContext(t.Context(), `CREATE TRIGGER fail_ranking BEFORE INSERT ON report_rankings
		BEGIN SELECT RAISE(ABORT, 'forced write failure'); END`); err != nil {
		t.Fatal(err)
	}
	failed := strings.Replace(validUpload, "2026-12-01T04:00:00Z", "2026-12-01T04:00:00.002Z", 1)
	checkUpload(failed, http.StatusInternalServerError)
	if got := readSnapshot(t, q, 2026); !reflect.DeepEqual(got, initial) {
		t.Fatalf("failed replacement changed the snapshot: %+v", got)
	}
	checkUpload(strings.Replace(failed, `"sam"`, `"new-listener"`, 1), http.StatusInternalServerError)
	if _, err := q.GetListenerUUID(t.Context(), "new-listener"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed new upload left a listener row: %v", err)
	}
	if _, err := pool.ExecContext(t.Context(), "DROP TRIGGER fail_ranking"); err != nil {
		t.Fatal(err)
	}

	atLimit := strings.Replace(emptyUpload, "04:00:00.001Z", "12:05:00.000Z", 1)
	checkUpload(strings.Replace(atLimit, `"sam"`, `"SAM"`, 1), http.StatusNoContent)
	checkUpload(validUpload, http.StatusNoContent)
	checkUpload(strings.Replace(emptyUpload, `"year":2026`, `"year":2025`, 1), http.StatusNoContent)
	latest := readSnapshot(t, q, 2026)
	boundary := time.Date(2026, time.December, 1, 12, 5, 0, 0, time.UTC)
	if report := latest.report; report.ListenerUUID != id || report.GeneratedAtUnix != boundary.UnixMilli() ||
		report.TotalPlays != 0 || report.FirstPlayUnix.Valid || report.Timezone != "UTC" {
		t.Fatalf("unexpected replacement report: %+v", report)
	}
	if len(latest.months) != 12 || len(latest.rankings) != 0 {
		t.Fatalf("unexpected replacement children: %+v", latest)
	}
	for i, month := range latest.months {
		if month.Plays != 0 || month.Month != int64(i+1) {
			t.Fatalf("unexpected replacement month: %+v", month)
		}
	}
	if other := readSnapshot(t, q, 2025).report; other.ListenerUUID != id {
		t.Fatalf("listener UUID for 2025 = %s, want %s", other.ListenerUUID, id)
	}
}

func TestConcurrentUploadsKeepNewestSnapshot(t *testing.T) {
	t.Parallel()

	route, pool := newUploadRoute(t)
	ctx := t.Context()
	var wg sync.WaitGroup
	for _, body := range []string{validUpload, emptyUpload} {
		wg.Go(func() {
			response := post(ctx, route, body, authorization, "application/json")
			if response.Code != http.StatusNoContent {
				t.Errorf("got %d, want 204: %s", response.Code, response.Body)
			}
		})
	}
	wg.Wait()
	latest := readSnapshot(t, db.New(pool), 2026)
	if latest.report.GeneratedAtUnix != 1796097600001 || latest.report.TotalPlays != 0 || len(latest.rankings) != 0 {
		t.Fatalf("concurrent uploads left the wrong snapshot: %+v", latest)
	}
	if len(latest.months) != 12 {
		t.Fatalf("concurrent uploads left %d months, want 12", len(latest.months))
	}
	for i, month := range latest.months {
		if month.Month != int64(i+1) || month.Plays != 0 {
			t.Fatalf("concurrent uploads left a mixed month: %+v", month)
		}
	}
}

func TestUploadDurationValidation(t *testing.T) {
	t.Parallel()
	const months = `"monthly_duration_ms":[400000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0],`
	base := strings.Replace(validUpload, `"top_tracks":`, months+`"top_tracks":`, 1)
	base = strings.Replace(base, `"name":"First","artist_name":"Artist","plays":2`, `"name":"First","artist_name":"Artist","plays":2,"duration_ms":400000,"duration_known_plays":2`, 1)
	for _, tc := range []struct {
		name, old, replacement string
		status                 int
	}{
		{"partial estimate", "", "", http.StatusNoContent},
		{"missing array", `"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0],`, "", http.StatusBadRequest},
		{"null array", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "null", http.StatusBadRequest},
		{"short array", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[400000]", http.StatusBadRequest},
		{"null bucket", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[null,0,0,0,0,0,0,0,0,0,0,0]", http.StatusBadRequest},
		{"fractional bucket", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[1.5,0,0,0,0,0,0,0,0,0,0,0]", http.StatusBadRequest},
		{"negative", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[-1,0,0,0,0,0,0,0,0,0,0,0]", http.StatusBadRequest},
		{"too many known", `[2,0,0,0,0,0,0,0,0,0,0,0]`, "[5,0,0,0,0,0,0,0,0,0,0,0]", http.StatusBadRequest},
		{"zero with known", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[0,0,0,0,0,0,0,0,0,0,0,0]", http.StatusBadRequest},
		{"december", `[400000,0,0,0,0,0,0,0,0,0,0,0]`, "[400000,0,0,0,0,0,0,0,0,0,0,1]", http.StatusBadRequest},
		{"incomplete rank", `,"duration_known_plays":2`, "", http.StatusBadRequest},
		{"null rank", `"duration_ms":400000`, `"duration_ms":null`, http.StatusBadRequest},
		{"rank exceeds month", `"duration_ms":400000`, `"duration_ms":400001`, http.StatusBadRequest},
		{"artist duration", `"name":"Artist","plays":3`, `"name":"Artist","plays":3,"duration_ms":1,"duration_known_plays":1`, http.StatusBadRequest},
		{"missing monthly pair", months, "", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			route, _ := newUploadRoute(t)
			body := base
			if tc.old != "" {
				if !strings.Contains(body, tc.old) {
					t.Fatalf("missing fixture fragment %q", tc.old)
				}
				body = strings.Replace(body, tc.old, tc.replacement, 1)
			}
			response := post(t.Context(), route, body, authorization, "application/json")
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body)
			}
		})
	}
}

func TestUploadDurationPersistence(t *testing.T) {
	t.Parallel()
	route, pool := newUploadRoute(t)
	body := strings.Replace(validUpload, `"top_tracks":`, `"monthly_duration_ms":[400000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":`, 1)
	body = strings.Replace(body, `"name":"First","artist_name":"Artist","plays":2`, `"name":"First","artist_name":"Artist","plays":2,"duration_ms":400000,"duration_known_plays":2`, 1)
	if response := post(t.Context(), route, body, authorization, "application/json"); response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	q := db.New(pool)
	before := readSnapshot(t, q, 2026)
	if before.months[0].DurationMs.Int64 != 400000 || !before.months[0].DurationMs.Valid || before.months[0].DurationKnownPlays.Int64 != 2 {
		t.Fatalf("month duration: %+v", before.months[0])
	}
	var found bool
	for _, rank := range before.rankings {
		if rank.Kind == "track" && rank.Rank == 1 {
			found = true
			if !rank.DurationMs.Valid || rank.DurationMs.Int64 != 400000 || !rank.DurationKnownPlays.Valid || rank.DurationKnownPlays.Int64 != 2 {
				t.Fatalf("track duration: %+v", rank)
			}
		}
	}
	if !found {
		t.Fatal("missing track rank")
	}
	if response := post(t.Context(), route, validUpload, authorization, "application/json"); response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	if after := readSnapshot(t, q, 2026); !reflect.DeepEqual(before, after) {
		t.Fatal("equal generation changed snapshot")
	}
	legacy := strings.Replace(validUpload, "04:00:00Z", "04:00:00.001Z", 1)
	if response := post(t.Context(), route, legacy, authorization, "application/json"); response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	after := readSnapshot(t, q, 2026)
	if after.report.ListenerUUID != before.report.ListenerUUID {
		t.Fatal("legacy replacement changed listener UUID")
	}
	for _, month := range after.months {
		if month.DurationMs.Valid || month.DurationKnownPlays.Valid {
			t.Fatalf("legacy replacement retained month duration: %+v", month)
		}
	}
	for _, rank := range after.rankings {
		if rank.DurationMs.Valid || rank.DurationKnownPlays.Valid {
			t.Fatalf("legacy replacement retained ranking duration: %+v", rank)
		}
	}
}
