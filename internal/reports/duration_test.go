package reports_test

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
)

func TestDurationExports(t *testing.T) {
	t.Parallel()
	pool := testdb.Open(t)
	q, err := db.Prepare(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"), func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) })
	identity, err := auth.New("proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	reports.Register(mux, pool, q, identity)
	tracks := make([]string, 20)
	for i := range tracks {
		tracks[i] = fmt.Sprintf(`{"name":"track %d","plays":1,"duration_ms":0,"duration_known_plays":0}`, i+1)
	}
	report := fmt.Sprintf(`{"timezone":"UTC","first_play":"2026-01-01T00:00:00Z","total_plays":21,"unique_tracks":20,"unresolved_plays":1,"monthly_plays":[21,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_ms":[400000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[%s],"top_artists":[],"top_albums":[{"name":"album","plays":2,"duration_ms":400000,"duration_known_plays":1}]}`, strings.Join(tracks, ","))
	body := fmt.Sprintf(`{"navidrome_username":"duration","schema_version":1,"year":2026,"generated_at":"2026-12-01T00:00:00Z","report":%s}`, report)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reports", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("upload: %d %s", res.Code, res.Body)
	}
	id, err := q.GetListenerUUID(t.Context(), "duration")
	if err != nil {
		t.Fatal(err)
	}
	get := func(file, user string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/reports/"+id+"/2026/"+file, nil)
		req.Header.Set("Remote-User", user)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}
	pageReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/wrapped/"+id+"/2026", nil)
	pageReq.Header.Set("Remote-User", "duration")
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, pageReq)
	rankingHTML, _, _ := strings.Cut(page.Body.String(), `<section id="activity"`)
	if page.Code != http.StatusOK || strings.Count(rankingHTML, "Duration unavailable") != 10 || !strings.Contains(rankingHTML, "Estimated 6m 40s (1 of 2 plays)") {
		t.Errorf("unexpected ranking duration labels: status %d", page.Code)
	}
	if strings.Contains(page.Body.String(), ">track 11<") {
		t.Error("track card must be limited to ten rankings")
	}
	for _, want := range []string{
		`aria-label="January, 21 plays · Estimated 6m 40s (2 of 21 plays)"`,
		`aria-label="February, 0 plays · Estimated 0s"`,
		`January · 21 plays · Estimated 6m 40s (2 of 21 plays)`,
	} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("activity missing %q", want)
		}
	}
	for month := time.January; month < time.December; month++ {
		if !strings.Contains(page.Body.String(), `data-month="`+month.String()+`"`) {
			t.Errorf("activity missing %s", month)
		}
	}
	res = get("report.json", "duration")
	if res.Code != http.StatusOK {
		t.Fatalf("JSON: %d", res.Code)
	}
	var got struct {
		Report struct {
			MonthlyDurationMS []int64 `json:"monthly_duration_ms"`
			MonthlyKnown      []int64 `json:"monthly_duration_known_plays"`
			Tracks            []struct {
				Duration *int64 `json:"duration_ms"`
				Known    *int64 `json:"duration_known_plays"`
			} `json:"top_tracks"`
		} `json:"report"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Report.MonthlyDurationMS) != 12 || got.Report.MonthlyDurationMS[0] != 400000 || got.Report.MonthlyKnown[0] != 2 || len(got.Report.Tracks) != 20 || got.Report.Tracks[19].Duration == nil || *got.Report.Tracks[19].Duration != 0 || *got.Report.Tracks[19].Known != 0 {
		t.Fatalf("unexpected JSON: %+v", got.Report)
	}
	zip := readCSVZip(t, get("report.zip", "duration"))
	for name, want := range map[string][]string{"monthly_plays.csv": {"1", "21", "400000", "2"}, "top_tracks.csv": {"20", "track 20", "", "1", "0", "0"}, "top_albums.csv": {"1", "album", "", "2", "400000", "1"}} {
		rows := zip[name]
		index := 1
		if name == "top_tracks.csv" {
			index = 20
		}
		if !slices.Equal(rows[index], want) {
			t.Errorf("%s: %q, want %q", name, rows[index], want)
		}
	}
	if !slices.Equal(zip["monthly_plays.csv"][2], []string{"2", "0", "0", "0"}) {
		t.Error("zero month must be known zero")
	}
	if res := get("report.zip", "someone-else"); res.Code != http.StatusNotFound {
		t.Errorf("other owner: %d", res.Code)
	}
}

func TestRankingDurationLabels(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields, monthly, want string
	}{
		{"legacy", "", "", "Duration unavailable"},
		{"unknown", `,"duration_ms":0,"duration_known_plays":0`, `,"monthly_duration_ms":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[0,0,0,0,0,0,0,0,0,0,0,0]`, "Duration unavailable"},
		{"partial", `,"duration_ms":200499,"duration_known_plays":1`, `,"monthly_duration_ms":[200499,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[1,0,0,0,0,0,0,0,0,0,0,0]`, "Estimated 3m 20s (1 of 2 plays)"},
		{"round up", `,"duration_ms":200500,"duration_known_plays":2`, `,"monthly_duration_ms":[200500,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0]`, "Estimated 3m 21s"},
		{"long", `,"duration_ms":122700000,"duration_known_plays":2`, `,"monthly_duration_ms":[122700000,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0]`, "Estimated 34h 5m"},
		{"subsecond", `,"duration_ms":1,"duration_known_plays":2`, `,"monthly_duration_ms":[1,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[2,0,0,0,0,0,0,0,0,0,0,0]`, "Estimated 0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := testdb.Open(t)
			q, err := db.Prepare(t.Context(), pool)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := q.Close(); err != nil {
					t.Error(err)
				}
			})
			mux := http.NewServeMux()
			ingest.Register(mux, pool, []byte("test-token"), func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) })
			identity, err := auth.New("proxy", "")
			if err != nil {
				t.Fatal(err)
			}
			reports.Register(mux, pool, q, identity)
			entry := fmt.Sprintf(`{"name":"A very long title with a sparse ranking","plays":2%s}`, tc.fields)
			body := fmt.Sprintf(`{"navidrome_username":"listener","schema_version":1,"year":2026,"generated_at":"2026-12-01T00:00:00Z","report":{"timezone":"UTC","first_play":"2026-01-01T00:00:00Z","total_plays":2,"unique_tracks":1,"unresolved_plays":0,"monthly_plays":[2,0,0,0,0,0,0,0,0,0,0,0]%s,"top_tracks":[%s],"top_artists":[],"top_albums":[%s]}}`, tc.monthly, entry, entry)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reports", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer test-token")
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			if res.Code != http.StatusNoContent {
				t.Fatalf("upload: %d %s", res.Code, res.Body)
			}
			id, err := q.GetListenerUUID(t.Context(), "listener")
			if err != nil {
				t.Fatal(err)
			}
			req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/wrapped/"+id+"/2026", nil)
			req.Header.Set("Remote-User", "listener")
			res = httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			if res.Code != http.StatusOK {
				t.Fatalf("page: %d %s", res.Code, res.Body)
			}
			rankingHTML, _, _ := strings.Cut(res.Body.String(), `<section id="activity"`)
			if count := strings.Count(rankingHTML, tc.want); count != 2 {
				t.Errorf("label %q appears %d times, want track and album", tc.want, count)
			}
			if !strings.Contains(res.Body.String(), `aria-label="January, 2 plays · `+tc.want+`"`) {
				t.Errorf("monthly activity missing %q", tc.want)
			}
			zeroLabel := "Estimated 0s"
			if tc.name == "legacy" {
				zeroLabel = "Duration unavailable"
			}
			if !strings.Contains(res.Body.String(), `aria-label="November, 0 plays · `+zeroLabel+`"`) {
				t.Errorf("zero month missing %q", zeroLabel)
			}
		})
	}
}
