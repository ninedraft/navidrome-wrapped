package reports_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
)

func TestPrivateReports(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool := testdb.Open(t)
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
	cutoff := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	ingest.Register(mux, pool, []byte("test-token"), func() time.Time { return cutoff })
	identity, err := auth.New("proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	reports.Register(mux, pool, queries, identity)

	listening := fmt.Sprintf(`{
		"timezone":"UTC","first_play":%q,"total_plays":4,"unique_tracks":3,"unresolved_plays":1,
		"monthly_plays":[0,0,0,0,0,0,0,0,0,0,4,0],
		"top_tracks":[{"name":"North, \"Live\"","artist_name":"Signals, \"The\"","plays":2},{"name":"=2+2","artist_name":" +1","plays":1}],
		"top_artists":[{"name":"Signals, \"The\"","plays":3}],
		"top_albums":[{"name":"Routes","artist_name":"","plays":3}],
		"top_genres":[{"name":"Rock & Roll","plays":3},{"name":"Folk","plays":2}]
	}`, cutoff.Add(-time.Millisecond).Format(time.RFC3339Nano))
	const empty = `{
		"timezone":"UTC","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,
		"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],
		"top_tracks":[],"top_artists":[],"top_albums":[]
	}`
	uploadYear := func(username, report string, year int, generated string) string {
		t.Helper()
		body := fmt.Sprintf(`{"navidrome_username":%q,"schema_version":1,"year":%d,"generated_at":%q,"report":%s}`, username, year, generated, report)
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
	upload := func(username, report string) string {
		t.Helper()
		return uploadYear(username, report, 2026, "2026-12-01T02:00:00+02:00")
	}
	// A lossy 2×2 WebP used for both track and album covers.
	const encoded = "UklGRjgAAABXRUJQVlA4ICwAAACwAQCdASoCAAIAAgA0JaACdLoABDAAAP7wm0P/EOdu/gVsU/8Buvi2XwAAAA=="
	withCovers := strings.Replace(listening, `"plays":2}`, `"plays":2,"cover_base64":"`+encoded+`"}`, 1)
	withCovers = strings.ReplaceAll(withCovers, `"artist_name":"","plays":3}`, `"artist_name":"","plays":3,"cover_base64":"`+encoded+`"}`)
	ownerID := upload("sam", withCovers)
	uploadYear("sam", strings.Replace(empty, `"UTC"`, `"America/New_York"`, 1), 2024, "2026-12-01T00:00:00Z")
	partialID := uploadYear("partial", strings.Replace(empty, `"UTC"`, `"Asia/Nicosia"`, 1), 2026, "2026-03-29T01:30:00.999Z")
	emptyID := upload("pat", empty)
	sharedID := upload("quinn", withCovers)
	tieID := upload("tie", `{
		"timezone":"UTC","first_play":"2026-01-01T00:00:00Z","total_plays":90,"unique_tracks":20,"unresolved_plays":0,
		"monthly_plays":[45,45,0,0,0,0,0,0,0,0,0,0],
		"top_tracks":[{"name":"North","plays":13},{"name":"East","plays":11},{"name":"South","plays":10},
			{"name":"West","plays":9},{"name":"Up","plays":8},{"name":"Down","plays":7},
			{"name":"A","plays":6},{"name":"B","plays":5},{"name":"C","plays":4},{"name":"D","plays":4},{"name":"E","plays":4},
			{"name":"F","plays":1},{"name":"G","plays":1},{"name":"H","plays":1},{"name":"I","plays":1},
			{"name":"J","plays":1},{"name":"K","plays":1},{"name":"L","plays":1},{"name":"M","plays":1},{"name":"N","plays":1}],
		"top_artists":[],"top_albums":[]
	}`)

	formulaValues := []struct{ input, exported string }{
		{"=1+1", "'=1+1"}, {"+cmd", "'+cmd"}, {"-1", "'-1"}, {"@sum", "'@sum"},
		{"\ttab", "'\ttab"}, {"\rcarriage", "'\rcarriage"}, {"\nnewline", "'\nnewline"},
		{"  =1", "'  =1"}, {"\u00a0+1", "'\u00a0+1"}, {"\u3000@wide", "'\u3000@wide"},
		{"＝1", "'＝1"}, {"＋1", "'＋1"}, {"－1", "'－1"}, {"＠sum", "'＠sum"},
		{"Normal, \"quoted\"\nline", "Normal, \"quoted\"\nline"}, {" safe", " safe"},
	}
	entries := make([]map[string]any, 0, len(formulaValues))
	plainEntries := make([]map[string]any, 0, len(formulaValues))
	for _, value := range formulaValues {
		entries = append(entries, map[string]any{"name": value.input, "artist_name": value.input, "plays": 1})
		plainEntries = append(plainEntries, map[string]any{"name": value.input, "plays": 1})
	}
	formulaReport, err := json.Marshal(map[string]any{
		"timezone": "UTC", "first_play": "2026-01-01T00:00:00Z", "total_plays": len(entries),
		"unique_tracks": len(entries), "unresolved_plays": 0,
		"monthly_plays": []int{len(entries), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		"top_tracks":    entries, "top_artists": plainEntries, "top_albums": entries, "top_genres": plainEntries,
	})
	if err != nil {
		t.Fatal(err)
	}
	formulaID := upload("formula", string(formulaReport))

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
	t.Run("stored snapshots", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			id                        string
			first                     any
			total, unique, unresolved int
			rankings                  []string
		}{
			{ownerID, cutoff.UnixMilli() - 1, 4, 3, 1, []string{
				`album|1|Routes||3`, `artist|1|Signals, "The"||3`,
				`genre|1|Rock & Roll||3`, `genre|2|Folk||2`,
				`track|1|North, "Live"|Signals, "The"|2`, `track|2|=2+2| +1|1`,
			}},
			{emptyID, nil, 0, 0, 0, nil},
		} {
			var version, year, total, unique, unresolved int
			var generated int64
			var timezone string
			var first any
			err := pool.QueryRowContext(t.Context(), `SELECT schema_version, year, generated_at_unix, timezone, first_play_unix, total_plays, unique_tracks, unresolved_plays FROM reports WHERE listener_uuid = ? AND year = 2026`, tc.id).Scan(&version, &year, &generated, &timezone, &first, &total, &unique, &unresolved)
			if err != nil {
				t.Fatal(err)
			}
			if version != 1 || year != 2026 || generated != cutoff.UnixMilli() || timezone != "UTC" || first != tc.first || total != tc.total || unique != tc.unique || unresolved != tc.unresolved {
				t.Errorf("stored header for %s: %d %d %d %s %v %d %d %d", tc.id, version, year, generated, timezone, first, total, unique, unresolved)
			}
			rows, err := pool.QueryContext(t.Context(), `SELECT month, plays FROM report_months WHERE listener_uuid = ? AND year = 2026 ORDER BY month`, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			month := 0
			for rows.Next() {
				var gotMonth, plays int
				if err := rows.Scan(&gotMonth, &plays); err != nil {
					t.Fatal(err)
				}
				month++
				want := 0
				if month == 11 {
					want = tc.total
				}
				if gotMonth != month || plays != want {
					t.Errorf("stored month %d: got %d plays %d, want %d", month, gotMonth, plays, want)
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if month != 12 {
				t.Errorf("stored month count = %d, want 12", month)
			}
			rows, err = pool.QueryContext(t.Context(), `SELECT kind, rank, name, coalesce(artist_name, ''), plays FROM report_rankings WHERE listener_uuid = ? AND year = 2026 ORDER BY kind, rank`, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for rows.Next() {
				var kind, name, artist string
				var rank, plays int
				if err := rows.Scan(&kind, &rank, &name, &artist, &plays); err != nil {
					t.Fatal(err)
				}
				got = append(got, fmt.Sprintf("%s|%d|%s|%s|%d", kind, rank, name, artist, plays))
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.rankings) {
				t.Errorf("stored rankings = %q, want %q", got, tc.rankings)
			}
		}
	})
	t.Run("access", func(t *testing.T) {
		t.Parallel()

		for _, path := range []string{overviewPath, exportBase + "report.json", exportBase + "report.csv", exportBase + "report.zip"} {
			get(t, path, http.StatusNotFound, "pat")
			get(t, strings.Replace(path, "/2026", "/2025", 1), http.StatusNotFound, "sam")
			get(t, strings.Replace(path, ownerID, "invalid-uuid", 1), http.StatusNotFound, "sam")
			get(t, path, http.StatusUnauthorized)
			get(t, path, http.StatusUnauthorized, "sam", "pat")
			get(t, path, http.StatusUnauthorized, "sam, pat")
		}
	})
	t.Run("entry", func(t *testing.T) {
		t.Parallel()

		get(t, "/", http.StatusUnauthorized, "  ")
		if got := get(t, "/", http.StatusFound, "SAM").Header().Get("Location"); got != overviewPath {
			t.Errorf("latest report redirect = %q", got)
		}
		if got := get(t, "/?year=2024", http.StatusFound, "sam").Header().Get("Location"); got != "/wrapped/"+ownerID+"/2024" {
			t.Errorf("previous report redirect = %q", got)
		}
		get(t, "/?year=2024", http.StatusNotFound, "pat")
		res := get(t, "/", http.StatusOK, "unassigned")
		for _, want := range []string{
			"No report available yet",
			"Wrapped has no saved report for your account.",
			"check that your account is assigned to the Wrapped plugin",
			"If it is assigned, a refresh may still be pending or may have failed.",
		} {
			if !strings.Contains(res.Body.String(), want) {
				t.Errorf("no-report page missing %q", want)
			}
		}
		if strings.Contains(res.Body.String(), "Sign out") {
			t.Error("proxy mode should leave sign-out to the proxy")
		}
		if got := get(t, "/", http.StatusFound, "pat").Header().Get("Location"); got != "/wrapped/"+emptyID+"/2026" {
			t.Errorf("zero-play report redirect = %q", got)
		}
		if !strings.Contains(res.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || res.Header().Get("Referrer-Policy") != "same-origin" {
			t.Errorf("no-report security headers: %v", res.Header())
		}
	})
	t.Run("overview", func(t *testing.T) {
		t.Parallel()

		res := get(t, overviewPath, http.StatusOK, "SAM")
		if res.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("overview content type: %s", res.Header().Get("Content-Type"))
		}
		html := res.Body.String()
		policy := res.Header().Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'", "style-src-attr 'unsafe-inline'", "img-src 'self' data:", "connect-src 'self'"} {
			if !slices.Contains(strings.Split(policy, "; "), directive) {
				t.Errorf("overview CSP missing %q: %s", directive, policy)
			}
		}
		for _, tag := range []string{"script", "style"} {
			_, after, opened := strings.Cut(html, "<"+tag+">")
			block, _, closed := strings.Cut(after, "</"+tag+">")
			hash := sha256.Sum256([]byte(block))
			want := tag + "-src 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"
			if !opened || !closed || !slices.Contains(strings.Split(policy, "; "), want) {
				t.Errorf("overview CSP missing %q: %s", want, policy)
			}
		}
		if res.Header().Get("Referrer-Policy") != "same-origin" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("overview security headers: %v", res.Header())
		}
		for _, text := range []string{
			"Navidrome Wrapped 2026",
			`<option value="2026" selected>2026</option>`,
			`<option value="2024">2024</option>`,
			`<dt>Total recorded plays</dt><dd class="total">4</dd>`,
			`<dt>Unresolved plays</dt><dd>1</dd>`,
			`up to (excluding) <time datetime="2026-12-01T00:00:00Z">Dec 1, 2026 00:00:00 UTC</time>`,
			"Reports use the listening history available in Navidrome at collection time. History may be incomplete.",
			"The annual cutoff is December 1 in the report timezone.",
			"Unresolved plays are scrobbles that could not be matched to tracks. They count toward totals and monthly activity. Rankings use matched tracks.",
			`id="artists-title">Top artists</h2>`,
			`id="genres-title">Top genres</h2>`,
			`<h3>Rock &amp; Roll</h3>`,
			`<span class="rank-copy">Folk</span><strong>2</strong>`,
			`aria-label="November, 4 plays · Duration unavailable"`,
			"November · Busiest month",
			"75.0% of recorded plays",
			`href="` + exportBase + `report.json"`,
			`href="` + exportBase + `report.zip" aria-label="Download CSV archive">CSV ZIP</a>`,
		} {
			if !strings.Contains(html, text) {
				t.Errorf("overview missing %q", text)
			}
		}
		if strings.Count(html, `data-month="`) != 11 || strings.Contains(html, `data-month="December"`) {
			t.Error("overview activity should show January through November")
		}
		if strings.Contains(html, "This saved report has zero recorded plays.") {
			t.Error("populated report should not show the zero-play message")
		}
		_, tracks, found := strings.Cut(html, `id="tracks"`)
		tracks, _, _ = strings.Cut(tracks, "</section>")
		if !found || strings.Count(tracks, "North,") != 1 {
			t.Error("the featured track should appear once, as the first ranking entry")
		}
		emptyPage := get(t, "/wrapped/"+emptyID+"/2026", http.StatusOK, "pat").Body.String()
		if !strings.Contains(emptyPage, "No genre data for this report.") {
			t.Error("overview should show the genres empty state for older snapshots")
		}
		for _, want := range []string{
			`<dd class="total">0</dd>`,
			"This saved report has zero recorded plays.",
			"No track rankings for this report.",
			"No monthly activity in this reporting period.",
		} {
			if !strings.Contains(emptyPage, want) {
				t.Errorf("zero-play report missing %q", want)
			}
		}
		if strings.Contains(emptyPage, "Unresolved plays are scrobbles") || strings.Contains(emptyPage, "No report available yet") {
			t.Error("zero-play report should omit the unresolved and no-report messages")
		}
	})
	t.Run("overview reporting period", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			path, user string
			want       []string
		}{
			{"/wrapped/" + partialID + "/2026", "partial", []string{
				`Generated <time datetime="2026-03-29T01:30:00.999Z">Mar 29, 2026 04:30:00.999 EEST</time> · Timezone Asia/Nicosia`,
				`from <time datetime="2025-12-31T22:00:00Z">Jan 1, 2026 00:00:00 EET</time>`,
				`up to (excluding) <time datetime="2026-03-29T01:30:00Z">Mar 29, 2026 04:30:00 EEST</time>`,
			}},
			{"/wrapped/" + ownerID + "/2024", "sam", []string{
				`Generated <time datetime="2026-12-01T00:00:00Z">Nov 30, 2026 19:00:00 EST</time> · Timezone America/New_York`,
				`from <time datetime="2024-01-01T05:00:00Z">Jan 1, 2024 00:00:00 EST</time>`,
				`up to (excluding) <time datetime="2024-12-01T05:00:00Z">Dec 1, 2024 00:00:00 EST</time>`,
			}},
		} {
			html := get(t, tc.path, http.StatusOK, tc.user).Body.String()
			for _, want := range tc.want {
				if !strings.Contains(html, want) {
					t.Errorf("overview %s missing %q", tc.path, want)
				}
			}
		}
	})
	t.Run("overview ties", func(t *testing.T) {
		t.Parallel()

		html := get(t, "/wrapped/"+tieID+"/2026", http.StatusOK, "tie").Body.String()
		if strings.Count(html, "<li value=") != 10 || strings.Count(html, `<li value="9">`) != 2 || strings.Contains(html, `>E</span>`) {
			t.Error("overview should show the first ten entries in export order, with two entries sharing rank 9")
		}
		tieExport := "/api/v1/reports/" + tieID + "/2026/"
		if body := get(t, tieExport+"report.json", http.StatusOK, "tie").Body.String(); !strings.Contains(body, `"name":"N"`) {
			t.Error("JSON export should include the twentieth track")
		}
		if body := get(t, tieExport+"report.csv", http.StatusOK, "tie").Body.String(); !strings.Contains(body, "track,,,20,N,,1\n") {
			t.Error("CSV export should include the twentieth track")
		}
		tracks := readCSVZip(t, get(t, tieExport+"report.zip", http.StatusOK, "tie"))["top_tracks.csv"]
		if len(tracks) != 21 || !slices.Equal(tracks[20], []string{"20", "N", "", "1", "", ""}) {
			t.Errorf("CSV ZIP should include the twentieth track at its stored rank: %q", tracks)
		}
		for _, want := range []string{"January · Tied for busiest month", `data-month="February" data-peak`} {
			if !strings.Contains(html, want) {
				t.Errorf("overview missing monthly tie %q", want)
			}
		}
	})
	t.Run("covers", func(t *testing.T) {
		t.Parallel()

		var count int
		var stored []byte
		err := pool.QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM blobs), blob FROM blobs LIMIT 1").Scan(&count, &stored)
		if err != nil || count != 1 {
			t.Fatalf("want one shared cover blob, got %d: %v", count, err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(stored))
		ownerCoverPath := exportBase + "covers/" + digest
		sharedCoverPath := strings.Replace(ownerCoverPath, ownerID, sharedID, 1)

		for _, tc := range []struct{ user, overview, cover string }{
			{"sam", overviewPath, ownerCoverPath},
			{"quinn", "/wrapped/" + sharedID + "/2026", sharedCoverPath},
		} {
			page := get(t, tc.overview, http.StatusOK, tc.user)
			if html := page.Body.String(); strings.Count(html, `src="`+tc.cover+`"`) != 3 || strings.Count(html, "<img ") != 3 {
				t.Errorf("overview for %s should use the stored cover in the recap, featured track, and album ranking", tc.user)
			}
			res := get(t, tc.cover, http.StatusOK, tc.user)
			if res.Header().Get("Content-Type") != "image/png" || res.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(res.Body.Bytes(), stored) {
				t.Errorf("cover for %s did not return the stored PNG with image headers", tc.user)
			}
			cover, err := png.Decode(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if cover.Bounds().Size() != image.Pt(2, 2) {
				t.Errorf("cover for %s has bounds %v, want 2×2", tc.user, cover.Bounds())
			}
		}

		get(t, ownerCoverPath, http.StatusUnauthorized)
		get(t, ownerCoverPath, http.StatusUnauthorized, "sam", "quinn")
		get(t, ownerCoverPath, http.StatusNotFound, "quinn")
		get(t, sharedCoverPath, http.StatusNotFound, "sam")
		get(t, strings.Replace(ownerCoverPath, ownerID, emptyID, 1), http.StatusNotFound, "pat")
		get(t, strings.Replace(ownerCoverPath, "/2026/", "/2025/", 1), http.StatusNotFound, "sam")
		for _, invalid := range []string{"abc", strings.ToUpper(digest), strings.Repeat("z", 64), strings.Repeat("0", 64)} {
			get(t, exportBase+"covers/"+invalid, http.StatusNotFound, "sam")
		}
	})
	t.Run("JSON", func(t *testing.T) {
		t.Parallel()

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

	t.Run("CSV formula escaping", func(t *testing.T) {
		t.Parallel()
		base := "/api/v1/reports/" + formulaID + "/2026/"
		res := get(t, base+"report.csv", http.StatusOK, "formula")
		rows, err := csv.NewReader(res.Body).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		archive := readCSVZip(t, get(t, base+"report.zip", http.StatusOK, "formula"))
		for _, kind := range []string{"track", "artist", "album", "genre"} {
			var rankingRows [][]string
			for _, row := range rows {
				if row[0] == kind {
					rankingRows = append(rankingRows, row)
				}
			}
			zipRows := archive["top_"+kind+"s.csv"]
			if len(rankingRows) != len(formulaValues) || len(zipRows) != len(formulaValues)+1 {
				t.Fatalf("%s row counts: CSV %d, ZIP %d", kind, len(rankingRows), len(zipRows))
			}
			for i, value := range formulaValues {
				if rankingRows[i][4] != value.exported || zipRows[i+1][1] != value.exported {
					t.Errorf("%s name %q: CSV %q, ZIP %q, want %q", kind, value.input, rankingRows[i][4], zipRows[i+1][1], value.exported)
				}
				if kind == "track" || kind == "album" {
					if rankingRows[i][5] != value.exported || zipRows[i+1][2] != value.exported {
						t.Errorf("%s artist %q: CSV %q, ZIP %q, want %q", kind, value.input, rankingRows[i][5], zipRows[i+1][2], value.exported)
					}
				}
			}
		}
		var stored []struct {
			Name       string
			ArtistName *string
		}
		query, err := pool.QueryContext(t.Context(), "SELECT name, artist_name FROM report_rankings WHERE listener_uuid = ? AND kind = 'track' ORDER BY rank", formulaID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := query.Close(); err != nil {
				t.Errorf("close rankings: %v", err)
			}
		}()
		for query.Next() {
			var row struct {
				Name       string
				ArtistName *string
			}
			if err := query.Scan(&row.Name, &row.ArtistName); err != nil {
				t.Fatal(err)
			}
			stored = append(stored, row)
		}
		if err := query.Err(); err != nil {
			t.Fatal(err)
		}
		if len(stored) != len(formulaValues) {
			t.Fatalf("stored %d rows, want %d", len(stored), len(formulaValues))
		}
		for i, value := range formulaValues {
			if stored[i].Name != value.input || stored[i].ArtistName == nil || *stored[i].ArtistName != value.input {
				t.Errorf("stored row %d = %+v, want original %q", i, stored[i], value.input)
			}
		}
	})

	t.Run("CSV", func(t *testing.T) {
		t.Parallel()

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
					[]string{"track", "", "", "2", "'=2+2", "' +1", "1"},
					[]string{"artist", "", "", "1", `Signals, "The"`, "", "3"},
					[]string{"album", "", "", "1", "Routes", "", "3"},
					[]string{"genre", "", "", "1", "Rock & Roll", "", "3"},
					[]string{"genre", "", "", "2", "Folk", "", "2"},
				)
			}
			if !slices.EqualFunc(rows, want, slices.Equal[[]string]) {
				t.Errorf("CSV for %s = %q, want %q", tc.user, rows, want)
			}
		}
	})
	t.Run("CSV ZIP", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct{ user, id, firstPlay, total, unique, unresolved string }{
			{"sam", ownerID, strconv.FormatInt(cutoff.UnixMilli()-1, 10), "4", "3", "1"},
			{"pat", emptyID, "", "0", "0", "0"},
		} {
			res := get(t, "/api/v1/reports/"+tc.id+"/2026/report.zip", http.StatusOK, tc.user)
			assertDownload(t, res, "application/zip", "report.zip")
			got := readCSVZip(t, res)
			want := map[string][][]string{
				"summary.csv": {
					{"key", "value"},
					{"schema_version", "1"},
					{"listener_uuid", tc.id},
					{"year", "2026"},
					{"generated_at_unix", strconv.FormatInt(cutoff.UnixMilli(), 10)},
					{"timezone", "UTC"},
					{"first_play_unix", tc.firstPlay},
					{"total_plays", tc.total},
					{"unique_tracks", tc.unique},
					{"unresolved_plays", tc.unresolved},
				},
				"monthly_plays.csv": {{"month", "plays", "duration_ms", "duration_known_plays"}},
				"top_tracks.csv":    {{"rank", "name", "artist_name", "plays", "duration_ms", "duration_known_plays"}},
				"top_artists.csv":   {{"rank", "name", "plays"}},
				"top_albums.csv":    {{"rank", "name", "artist_name", "plays", "duration_ms", "duration_known_plays"}},
				"top_genres.csv":    {{"rank", "name", "plays"}},
			}
			for i := range 12 {
				month, plays := i+1, "0"
				if month == 11 {
					plays = tc.total
				}
				want["monthly_plays.csv"] = append(want["monthly_plays.csv"], []string{strconv.Itoa(month), plays, "", ""})
			}
			if tc.user == "sam" {
				want["top_tracks.csv"] = append(want["top_tracks.csv"],
					[]string{"1", `North, "Live"`, `Signals, "The"`, "2", "", ""},
					[]string{"2", "'=2+2", "' +1", "1", "", ""},
				)
				want["top_artists.csv"] = append(want["top_artists.csv"], []string{"1", `Signals, "The"`, "3"})
				want["top_albums.csv"] = append(want["top_albums.csv"], []string{"1", "Routes", "", "3", "", ""})
				want["top_genres.csv"] = append(want["top_genres.csv"], []string{"1", "Rock & Roll", "3"}, []string{"2", "Folk", "2"})
			}
			if len(got) != len(want) {
				t.Errorf("CSV ZIP for %s has %d files, want %d", tc.user, len(got), len(want))
			}
			for name, rows := range want {
				if !slices.EqualFunc(got[name], rows, slices.Equal[[]string]) {
					t.Errorf("CSV ZIP %s for %s = %q, want %q", name, tc.user, got[name], rows)
				}
			}
		}
	})
}

func readCSVZip(t *testing.T, res *httptest.ResponseRecorder) map[string][][]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][][]string, len(archive.File))
	for _, file := range archive.File {
		if _, exists := files[file.Name]; exists {
			t.Fatalf("duplicate file %q", file.Name)
		}
		entry, err := file.Open()
		if err != nil {
			t.Fatalf("open %s: %v", file.Name, err)
		}
		rows, err := csv.NewReader(entry).ReadAll()
		closeErr := entry.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("read %s: %v (close: %v)", file.Name, err, closeErr)
		}
		files[file.Name] = rows
	}
	return files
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
