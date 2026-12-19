package reports_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
)

func TestConcurrentReportReadsAndIngest(t *testing.T) {
	t.Parallel()

	const rounds, readsPerWorker = 16, 4
	const owner, other = "listener-a", "listener-b"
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
	var dbPath string
	if err := pool.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&dbPath); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	ingest.Register(mux, pool, []byte("test-token"), func() time.Time { return cutoff })
	identity, err := auth.New("proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	reports.Register(mux, pool, queries, identity)

	fixture := func(user string, generation int) (time.Time, string) {
		generated := cutoff.Add(time.Duration(generation) * time.Second)
		resolved := generation + 2
		listening := fmt.Sprintf(`{
			"timezone":"UTC","first_play":"2026-11-30T23:59:59.999Z",
			"total_plays":%d,"unique_tracks":1,"unresolved_plays":1,
			"monthly_plays":[0,0,0,0,0,0,0,0,0,0,%d,0],
			"top_tracks":[{"name":%q,"plays":%d}],"top_artists":[],"top_albums":[]
		}`, resolved+1, resolved+1, fmt.Sprintf("%s track %d", user, generation), resolved)
		return generated, listening
	}
	upload := func(user string, generation int) time.Duration {
		generated, listening := fixture(user, generation)
		body := fmt.Sprintf(`{"navidrome_username":%q,"schema_version":1,"year":2026,"generated_at":%q,"report":%s}`,
			user, generated.Format(time.RFC3339), listening)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/reports", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		start := time.Now()
		mux.ServeHTTP(res, req)
		elapsed := time.Since(start)
		if res.Code != http.StatusNoContent {
			t.Errorf("upload %s generation %d: HTTP %d: %s", user, generation, res.Code, res.Body)
		}
		return elapsed
	}
	get := func(user, path string, status int) ([]byte, time.Duration) {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set("Remote-User", user)
		res := httptest.NewRecorder()
		start := time.Now()
		mux.ServeHTTP(res, req)
		elapsed := time.Since(start)
		if res.Code != status || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("GET %s as %s: HTTP %d, want %d with private, no-store", path, user, res.Code, status)
		}
		if status == http.StatusNotFound && res.Body.String() != "404 page not found\n" {
			t.Errorf("GET %s as %s returned unexpected content in its 404", path, user)
		}
		return res.Body.Bytes(), elapsed
	}
	type route struct {
		format, path, user, foreignUser string
		previous                        []byte
	}
	var routes []route
	for _, users := range [][2]string{{owner, other}, {other, owner}} {
		user, foreignUser := users[0], users[1]
		upload(user, 1)
		id, err := queries.GetListenerUUID(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		base := "/api/v1/reports/" + id + "/2026/"
		for _, endpoint := range []struct{ format, path string }{
			{"HTML", "/wrapped/" + id + "/2026"}, {"JSON", base + "report.json"}, {"ZIP", base + "report.zip"},
		} {
			body, _ := get(user, endpoint.path, http.StatusOK)
			routes = append(routes, route{endpoint.format, endpoint.path, user, foreignUser, body})
		}
	}

	sample := func() (uint64, int64) {
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		wal, err := os.Stat(dbPath + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return memory.HeapAlloc, wal.Size()
	}
	initialHeap, initialWAL := sample()
	peakHeap, peakWAL := initialHeap, initialWAL
	var heap uint64
	var wal int64
	latency := make(map[string][]time.Duration)
	var before, after int
	for generation := 2; generation <= rounds+1; generation++ {
		start := make(chan struct{})
		var wg sync.WaitGroup
		type read struct {
			body         []byte
			own, foreign time.Duration
		}
		results := make([][readsPerWorker]read, len(routes))
		var newer, stale time.Duration
		for i, route := range routes {
			wg.Go(func() {
				<-start
				for j := range readsPerWorker {
					body, own := get(route.user, route.path, http.StatusOK)
					_, foreign := get(route.foreignUser, route.path, http.StatusNotFound)
					results[i][j] = read{body, own, foreign}
				}
			})
		}
		wg.Go(func() {
			<-start
			newer = upload(owner, generation)
		})
		wg.Go(func() {
			<-start
			stale = upload(owner, 0)
		})
		close(start)
		wg.Wait()
		latency["newer POST"] = append(latency["newer POST"], newer)
		latency["stale POST"] = append(latency["stale POST"], stale)
		for i, route := range routes {
			current := route.previous
			if route.user == owner {
				current, _ = get(route.user, route.path, http.StatusOK)
				if route.format == "JSON" {
					wantTime, wantJSON := fixture(owner, generation)
					assertConcurrentReportGeneration(t, current, wantTime, wantJSON)
				}
			}
			// Compare the entire response with quiescent reads bracketing the write.
			for _, result := range results[i] {
				switch {
				case bytes.Equal(result.body, route.previous):
					if route.user == owner {
						before++
					}
				case bytes.Equal(result.body, current):
					after++
				default:
					t.Errorf("generation %d: %s read as %s did not match a complete snapshot", generation, route.format, route.user)
				}
				latency[route.format+" GET"] = append(latency[route.format+" GET"], result.own)
				latency["cross-listener GET"] = append(latency["cross-listener GET"], result.foreign)
			}
			routes[i].previous = current
		}
		heap, wal = sample()
		peakHeap, peakWAL = max(peakHeap, heap), max(peakWAL, wal)
	}
	for _, name := range []string{"HTML GET", "JSON GET", "ZIP GET", "cross-listener GET", "newer POST", "stale POST"} {
		times := latency[name]
		slices.Sort(times)
		t.Logf("%s: n=%d p50=%s p95=%s max=%s", name, len(times),
			times[(len(times)-1)/2], times[(95*len(times)+99)/100-1], times[len(times)-1])
	}
	t.Logf("updated listener: %d reads before and %d reads after commit", before, after)
	t.Logf("sampled heap bytes (start/peak/end): %d/%d/%d, WAL bytes: %d/%d/%d",
		initialHeap, peakHeap, heap, initialWAL, peakWAL, wal)
}

func assertConcurrentReportGeneration(t *testing.T, body []byte, wantTime time.Time, wantJSON string) {
	t.Helper()
	var wantReport map[string]any
	if err := json.Unmarshal([]byte(wantJSON), &wantReport); err != nil {
		t.Fatal(err)
	}
	var got struct {
		GeneratedAt time.Time      `json:"generated_at"`
		Report      map[string]any `json:"report"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.GeneratedAt.Equal(wantTime) || !reflect.DeepEqual(got.Report, wantReport) {
		t.Fatalf("final JSON export = %s, want timestamp %s and report %s", body, wantTime, wantJSON)
	}
}
