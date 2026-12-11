package main_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestUploadSnapshot(t *testing.T) {
	t.Parallel()

	const endpoint = "https://wrapped.example.com/api/v1/reports"
	const token = "test-token"
	started := time.Date(2026, time.December, 5, 6, 0, 0, 123456789, time.FixedZone("test", 7200))
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": endpoint, "ingest_token": token, "report_year": "2025"}
		value, ok := values[key]
		return value, ok
	}, "on-load", started)
	if err != nil {
		t.Fatal(err)
	}
	report := wrapped.AggregateReport(settings, nil, nil)
	const want = `{"navidrome_username":"sam","schema_version":1,"year":2025,"generated_at":"2026-12-05T04:00:00.123Z",` +
		`"report":{"timezone":"UTC","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,` +
		`"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[],"top_artists":[],"top_albums":[]}}`

	for _, tt := range []struct {
		name     string
		statuses []int32
		wantErr  string
	}{
		{name: "accepted", statuses: []int32{204}},
		{name: "transport retry", statuses: []int32{0, 204}},
		{name: "server retry", statuses: []int32{503, 204}},
		{name: "server retry exhausted", statuses: []int32{500, 503}, wantErr: "HTTP 503"},
		{name: "transport retry exhausted", statuses: []int32{0, 0}, wantErr: "transport failed"},
		{name: "unauthorized", statuses: []int32{401}, wantErr: "HTTP 401"},
		{name: "redirect", statuses: []int32{307}, wantErr: "HTTP 307"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			err := wrapped.UploadSnapshot(func(request host.HTTPRequest) (*host.HTTPResponse, error) {
				if calls >= len(tt.statuses) {
					t.Fatal("sent an unexpected request")
				}
				if request.Method != "POST" || request.URL != endpoint || !request.NoFollowRedirects ||
					request.Headers["Content-Type"] != "application/json" || request.Headers["Authorization"] != "Bearer "+token {
					t.Fatal("unexpected upload request")
				}
				if string(request.Body) != want {
					t.Fatalf("body = %s, want %s", request.Body, want)
				}
				status := tt.statuses[calls]
				calls++
				if status == 0 {
					return nil, errors.New("transport error containing " + token)
				}
				return &host.HTTPResponse{StatusCode: status, Body: []byte(token)}, nil
			}, settings, "sam", started, report)
			if calls != len(tt.statuses) {
				t.Errorf("sent %d requests, want %d", calls, len(tt.statuses))
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), token) {
				t.Errorf("expected a safe error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}
