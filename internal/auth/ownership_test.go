package auth_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
	"github.com/ninedraft/navidrome-wrapped/internal/testdb"
)

func TestReportOwnershipModes(t *testing.T) {
	t.Parallel()
	pool := testdb.Open(t)
	queries, err := db.Prepare(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := queries.Close(); err != nil {
			t.Error(err)
		}
	})
	ingestMux := http.NewServeMux()
	ingest.Register(ingestMux, pool, []byte("token"), func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) })
	const cover = "UklGRjgAAABXRUJQVlA4ICwAAACwAQCdASoCAAIAAgA0JaACdLoABDAAAP7wm0P/EOdu/gVsU/8Buvi2XwAAAA=="
	for _, user := range []string{"sam", "quinn"} {
		body := fmt.Sprintf(`{"navidrome_username":%q,"schema_version":1,"year":2026,"generated_at":"2026-12-01T00:00:00Z","report":{"timezone":"UTC","first_play":"2026-01-01T00:00:00Z","total_plays":1,"unique_tracks":1,"unresolved_plays":0,"monthly_plays":[1,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[{"name":"Private Track","plays":1,"cover_base64":%q}],"top_artists":[],"top_albums":[]}}`, user, cover)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reports", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer token")
		req.Header.Set("Content-Type", "application/json")
		res := serve(ingestMux, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("upload %s: %d %s", user, res.Code, res.Body)
		}
	}
	owner, err := queries.GetListenerUUID(t.Context(), "sam")
	if err != nil {
		t.Fatal(err)
	}
	var digest string
	if err := pool.QueryRowContext(t.Context(), "SELECT lower(hex(cover_blob_id)) FROM report_rankings WHERE listener_uuid = ? AND cover_blob_id IS NOT NULL", owner).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/reports/" + owner + "/2026/"
	paths := []string{"/wrapped/" + owner + "/2026", base + "report.json", base + "report.csv", base + "report.zip", base + "covers/" + digest}
	for _, mode := range []string{"proxy", "navidrome"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var identity *auth.Auth
			var err error
			if mode == "proxy" {
				identity, err = auth.New(mode, "")
			} else {
				identity, err = auth.New(mode, "https://navidrome.example")
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "navidrome" {
				identity.SetTransportForTest(roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if err := r.ParseForm(); err != nil {
						return nil, err
					}
					body := fmt.Sprintf(`{"subsonic-response":{"status":"ok","user":{"username":%q}}}`, r.Form.Get("u"))
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
				}))
			}
			mux := http.NewServeMux()
			identity.Register(mux)
			reports.Register(mux, pool, queries, identity)
			cookies := map[string]*http.Cookie{}
			if mode == "navidrome" {
				for _, user := range []string{"sam", "quinn", "unassigned"} {
					cookies[user] = loginCookie(t, mux, loginRequest(t, user, "/"))
				}
			}
			for _, path := range paths {
				for _, user := range []string{"sam", "quinn", "unassigned", ""} {
					req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
					if mode == "proxy" && user != "" {
						req.Header.Set("Remote-User", user)
					}
					if mode == "navidrome" {
						req.Header.Set("Remote-User", "sam")
						if user != "" {
							req.AddCookie(cookies[user])
						}
					}
					res := serve(mux, req)
					want := http.StatusNotFound
					if user == "sam" {
						want = http.StatusOK
					}
					if user == "" {
						want = http.StatusUnauthorized
						if mode == "navidrome" && path == paths[0] {
							want = http.StatusFound
						}
					}
					if res.Code != want || res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
						t.Errorf("%s as %q: status %d, cache %q, nosniff %q; want %d", path, user, res.Code, res.Header().Get("Cache-Control"), res.Header().Get("X-Content-Type-Options"), want)
					}
					if want != http.StatusOK && strings.Contains(res.Body.String(), "Private Track") {
						t.Errorf("%s leaked private data to %q", path, user)
					}
					if mode == "navidrome" && user == "" && path == paths[0] && res.Header().Get("Location") != "/?next="+url.QueryEscape(path) {
						t.Errorf("bookmark redirect = %q", res.Header().Get("Location"))
					}
				}
			}
		})
	}
}
