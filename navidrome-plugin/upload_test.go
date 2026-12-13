package main_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestUploadSnapshot(t *testing.T) {
	t.Parallel()

	endpoint := testIngestURL()
	const token = "test-token"
	started := time.Date(2026, time.December, 5, 6, 0, 0, 123456789, time.FixedZone("test", 7200))
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": endpoint, "ingest_token": token}
		value, ok := values[key]
		return value, ok
	}, 2025, started)
	if err != nil {
		t.Fatal(err)
	}
	report := wrapped.AggregateReport(settings, nil, nil)
	const want = `{"navidrome_username":"sam","schema_version":1,"year":2025,"generated_at":"2026-12-05T04:00:00.123Z",` +
		`"report":{"timezone":"UTC","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,` +
		`"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_ms":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[],"top_artists":[],"top_albums":[]}}`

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
			}, func(uri string) (string, []byte, error) {
				t.Fatalf("unexpected cover lookup: %s", uri)
				return "", nil, nil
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

func TestUploadSnapshotCoverBudget(t *testing.T) {
	t.Parallel()

	const (
		maxBody = 8 << 20
		maxRaw  = 1 << 20
		user    = "sam +&"
		framing = len(`,"cover_base64":""`)
	)
	started := time.Date(2026, time.November, 15, 0, 0, 0, 0, time.UTC)
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "test-token"}
		value, ok := values[key]
		return value, ok
	}, 2026, started)
	if err != nil {
		t.Fatal(err)
	}

	var plays []host.ScrobbleRef
	tracks := make(map[string]*types.Track)
	for i := range 9 {
		id := fmt.Sprintf("track+%d&", i)
		plays = append(plays, host.ScrobbleRef{MediaFileID: id, SubmissionTime: started.Unix() - 1})
		tracks[id] = &types.Track{ID: id, Title: id, AlbumID: "album &", Album: "Album"}
	}
	tracks["track+0&"].Participants = []types.ArtistRef{{ID: "artist", Name: "Artist", Role: "artist"}}
	report := wrapped.AggregateReport(settings, plays, tracks)
	send := func(body *[]byte) func(host.HTTPRequest) (*host.HTTPResponse, error) {
		return func(req host.HTTPRequest) (*host.HTTPResponse, error) {
			*body = req.Body
			return &host.HTTPResponse{StatusCode: 204}, nil
		}
	}
	var baseline []byte
	missing := func(string) (string, []byte, error) { return "", nil, nil }
	if err := wrapped.UploadSnapshot(send(&baseline), missing, settings, user, started, report); err != nil {
		t.Fatal(err)
	}

	large := make([]byte, maxRaw)
	remaining := maxBody - len(baseline) - 6*framing - 5*base64.StdEncoding.EncodedLen(maxRaw-1)
	report.TopTracks[0].Name += strings.Repeat("x", remaining%4)
	album := large[:remaining/4*3]
	for _, over := range []int{0, 1} {
		report.TopTracks[0].Name += strings.Repeat("x", over)
		var body []byte
		calls := 0
		err := wrapped.UploadSnapshot(send(&body), func(uri string) (string, []byte, error) {
			calls++
			u, err := url.Parse(uri)
			if err != nil || u.Path != "getCoverArt" || u.Query().Get("u") != user || u.Query().Get("size") != "512" {
				t.Fatalf("unexpected cover request %q", uri)
			}
			switch u.Query().Get("id") {
			case "mf-track+0&", "mf-track+1&", "mf-track+2&", "mf-track+3&", "mf-track+4&":
				return "image/jpeg", large[:maxRaw-1], nil
			case "mf-track+5&":
				return "image/jpeg", large, nil
			case "mf-track+6&":
				return "", nil, errors.New("cover lookup failed")
			case "mf-track+7&":
				return "image/jpeg", nil, nil
			case "mf-track+8&":
				return "text/xml", []byte("<error/>"), nil
			case "al-album &":
				return "image/jpeg", album, nil
			default:
				t.Fatalf("unexpected artwork ID in %q", uri)
				return "", nil, nil
			}
		}, settings, user, started, report)
		if err != nil {
			t.Fatal(err)
		}
		if calls != 10 {
			t.Errorf("cover lookups = %d, want 10", calls)
		}
		if len(body) > maxBody || (over == 0 && len(body) != maxBody) {
			t.Errorf("body size = %d with %d extra metadata bytes", len(body), over)
		}
		if got, want := bytes.Count(body, []byte(`"cover_base64":`)), 6-over; got != want {
			t.Errorf("cover count = %d, want %d", got, want)
		}
		hasAlbumCover := bytes.Contains(body, []byte(`"top_albums":[{"name":"Album","plays":9,"cover_base64":`))
		if hasAlbumCover != (over == 0) {
			t.Errorf("album cover present = %t with %d extra metadata bytes", hasAlbumCover, over)
		}
	}
}
