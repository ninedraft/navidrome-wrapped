package reports_test

import (
	"encoding/csv"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

func TestPrivateReports(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool, err := storage.Open(filepath.Join(t.TempDir(), "wrapped.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close storage: %v", err)
		}
	})
	if err := migrator.Up(ctx, slog.New(slog.DiscardHandler), pool); err != nil {
		t.Fatal(err)
	}
	queries, err := db.Prepare(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := queries.Close(); err != nil {
			t.Errorf("close queries: %v", err)
		}
	})
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"))
	reports.Register(mux, pool, queries)

	cutoff := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	listening := fmt.Sprintf(`{
		"timezone":"UTC","first_play":%q,"total_plays":4,"unique_tracks":3,"unresolved_plays":1,
		"monthly_plays":[0,0,0,0,0,0,0,0,0,0,4,0],
		"top_tracks":[{"name":"North, \"Live\"","artist_name":"Signals, \"The\"","plays":2},{"name":"=2+2","plays":1}],
		"top_artists":[{"name":"Signals, \"The\"","plays":3}],
		"top_albums":[{"name":"Routes","artist_name":"","plays":3}]
	}`, cutoff.Add(-time.Millisecond).Format(time.RFC3339Nano))
	const empty = `{
		"timezone":"UTC","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,
		"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],
		"top_tracks":[],"top_artists":[],"top_albums":[]
	}`
	upload := func(username, report string) string {
		t.Helper()
		body := fmt.Sprintf(`{"navidrome_username":%q,"schema_version":1,"year":2026,"generated_at":"2026-12-01T02:00:00+02:00","report":%s}`, username, report)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/reports", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("upload for %s got %d: %s", username, res.Code, res.Body)
		}
		id, err := queries.GetListenerUUID(ctx, username)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ownerID := upload("sam", listening)
	emptyID := upload("pat", empty)

	get := func(t *testing.T, path string, status int, users ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		for _, user := range users {
			req.Header.Add("Remote-User", user)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != status || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("GET %s for %q got %d, cache %q: %s", path, users, res.Code, res.Header().Get("Cache-Control"), res.Body)
		}
		return res
	}
	exportBase := "/api/v1/reports/" + ownerID + "/2026/"
	overviewPath := "/wrapped/" + ownerID + "/2026"
	t.Run("access", func(t *testing.T) {
		for _, path := range []string{overviewPath, exportBase + "report.json", exportBase + "report.csv"} {
			get(t, path, http.StatusNotFound, "pat")
			get(t, strings.Replace(path, "/2026", "/2025", 1), http.StatusNotFound, "sam")
			get(t, strings.Replace(path, ownerID, "invalid-uuid", 1), http.StatusNotFound, "sam")
			get(t, path, http.StatusUnauthorized)
			get(t, path, http.StatusUnauthorized, "sam", "pat")
		}
	})
	t.Run("overview", func(t *testing.T) {
		res := get(t, overviewPath, http.StatusOK, "SAM")
		if res.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("overview content type: %s", res.Header().Get("Content-Type"))
		}
		for _, text := range []string{
			"Navidrome Wrapped 2026",
			`<strong class="total">4</strong> Total recorded plays`,
			`href="` + exportBase + `report.json"`,
			`href="` + exportBase + `report.csv"`,
		} {
			if !strings.Contains(res.Body.String(), text) {
				t.Errorf("overview missing %q", text)
			}
		}
	})
	t.Run("JSON", func(t *testing.T) {
		for _, tc := range []struct{ user, id, report string }{
			{"sam", ownerID, listening},
			{"pat", emptyID, empty},
		} {
			path := "/api/v1/reports/" + tc.id + "/2026/report.json"
			res := get(t, path, http.StatusOK, tc.user)
			assertDownload(t, res, "application/json", "report.json")
			want := fmt.Sprintf(`{"schema_version":1,"listener_uuid":%q,"year":2026,"generated_at":%q,"report":%s}`, tc.id, cutoff.Format(time.RFC3339Nano), tc.report)
			var actual, expected any
			if err := json.Unmarshal([]byte(want), &expected); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(res.Body.Bytes(), &actual); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Errorf("JSON for %s = %s, want %s", tc.user, res.Body, want)
			}
		}
	})
	t.Run("CSV", func(t *testing.T) {
		for _, tc := range []struct{ user, id, firstPlay, total string }{
			{"sam", ownerID, strconv.FormatInt(cutoff.UnixMilli()-1, 10), "4"},
			{"pat", emptyID, "", "0"},
		} {
			path := "/api/v1/reports/" + tc.id + "/2026/report.csv"
			res := get(t, path, http.StatusOK, tc.user)
			assertDownload(t, res, "text/csv; charset=utf-8", "report.csv")
			rows, err := csv.NewReader(res.Body).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			unique, unresolved := "0", "0"
			if tc.user == "sam" {
				unique, unresolved = "3", "1"
			}
			want := [][]string{
				{"section", "key", "value", "rank", "name", "artist_name", "plays"},
				{"report", "schema_version", "1", "", "", "", ""},
				{"report", "listener_uuid", tc.id, "", "", "", ""},
				{"report", "year", "2026", "", "", "", ""},
				{"report", "generated_at_unix", strconv.FormatInt(cutoff.UnixMilli(), 10), "", "", "", ""},
				{"report", "timezone", "UTC", "", "", "", ""},
				{"report", "first_play_unix", tc.firstPlay, "", "", "", ""},
				{"report", "total_plays", tc.total, "", "", "", ""},
				{"report", "unique_tracks", unique, "", "", "", ""},
				{"report", "unresolved_plays", unresolved, "", "", "", ""},
			}
			for month := 1; month <= 12; month++ {
				plays := "0"
				if month == 11 {
					plays = tc.total
				}
				want = append(want, []string{"month", strconv.Itoa(month), "", "", "", "", plays})
			}
			if tc.user == "sam" {
				want = append(want,
					[]string{"track", "", "", "1", `North, "Live"`, `Signals, "The"`, "2"},
					[]string{"track", "", "", "2", "'=2+2", "", "1"},
					[]string{"artist", "", "", "1", `Signals, "The"`, "", "3"},
					[]string{"album", "", "", "1", "Routes", "", "3"},
				)
			}
			if !reflect.DeepEqual(rows, want) {
				t.Errorf("CSV for %s = %q, want %q", tc.user, rows, want)
			}
		}
	})
}

func assertDownload(t *testing.T, res *httptest.ResponseRecorder, contentType, filename string) {
	t.Helper()
	if got := res.Header().Get("Content-Type"); got != contentType {
		t.Errorf("Content-Type = %q, want %q", got, contentType)
	}
	if got := res.Header().Get("Content-Disposition"); got != `attachment; filename="`+filename+`"` {
		t.Errorf("Content-Disposition = %q, want attachment %q", got, filename)
	}
}
