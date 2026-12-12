package main_test

import (
	"encoding/json/v2"
	"fmt"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestAggregateReport(t *testing.T) {
	t.Parallel()

	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{
			"ingest_url": "https://wrapped.example.com/api/v1/reports", "ingest_token": "test-token",
			"report_timezone": "Asia/Nicosia",
		}
		value, ok := values[key]
		return value, ok
	}, "nightly", time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}

	january := time.Date(2026, time.January, 3, 0, 0, 0, 0, time.UTC).Unix()
	february := time.Date(2026, time.January, 31, 22, 0, 0, 0, time.UTC).Unix()
	resolved := map[string]*types.Track{
		"a": {
			ID: "resolved-a", Title: "Song", Artist: "Primary & Guest", AlbumID: "album", Album: "Release", AlbumArtist: "Various",
			Genres: []string{"Rock | Alternative", " rock ", "NA", "N/A", " "},
			Participants: []types.ArtistRef{
				{ID: "composer", Name: "Composer", Role: "composer"},
				{ID: "primary", Name: "Primary", Role: "artist"},
				{ID: "guest", Name: "Guest", Role: "artist"},
			},
		},
		"b":        {ID: "resolved-b", Title: "Other", AlbumID: "album", Album: "Release", AlbumArtist: "Various", Genres: []string{"ROCK"}},
		"excluded": {Genres: []string{"December"}},
	}
	resolved["alias"] = resolved["b"]
	report := wrapped.AggregateReport(settings, []host.ScrobbleRef{
		{MediaFileID: "a", SubmissionTime: january},
		{MediaFileID: "a", SubmissionTime: january},
		{MediaFileID: "missing", SubmissionTime: january - 1},
		{MediaFileID: "b", SubmissionTime: february},
		{MediaFileID: "alias", SubmissionTime: february},
		{MediaFileID: "excluded", SubmissionTime: settings.EndUnix},
	}, resolved)
	want := `{"timezone":"Asia/Nicosia","first_play":"2026-01-02T23:59:59Z","total_plays":5,` +
		`"unique_tracks":4,"unresolved_plays":1,"monthly_plays":[3,2,0,0,0,0,0,0,0,0,0,0],` +
		`"top_tracks":[{"name":"Song","artist_name":"Primary & Guest","plays":2},{"name":"Other","plays":2}],` +
		`"top_artists":[{"name":"Primary","plays":2}],"top_albums":[{"name":"Release","artist_name":"Various","plays":4}],` +
		`"top_genres":[{"name":"Rock","plays":4},{"name":"Alternative","plays":2}]}`
	got, err := json.Marshal(report)
	if err != nil || string(got) != want {
		t.Fatalf("report = %s, %v; want %s", got, err, want)
	}

	empty, err := json.Marshal(wrapped.AggregateReport(settings, nil, nil))
	want = `{"timezone":"Asia/Nicosia","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,` +
		`"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[],"top_artists":[],"top_albums":[]}`
	if err != nil || string(empty) != want {
		t.Fatalf("empty report = %s, %v; want %s", empty, err, want)
	}

	var plays []host.ScrobbleRef
	for i := 20; i >= 0; i-- {
		id := fmt.Sprintf("%02d", i)
		plays = append(plays, host.ScrobbleRef{MediaFileID: id, SubmissionTime: january})
		resolved[id] = &types.Track{
			ID: id, Title: id, AlbumID: id, Album: id,
			Genres:       []string{id},
			Participants: []types.ArtistRef{{ID: id, Name: id, Role: "artist"}},
		}
	}
	plays = append(plays, plays[0])
	report = wrapped.AggregateReport(settings, plays, resolved)
	if len(report.TopTracks) != 20 || len(report.TopArtists) != 20 || len(report.TopAlbums) != 20 || len(report.TopGenres) != 20 {
		t.Fatal("expected 20 entries in each ranking")
	}
	for i, want := range []string{"20", "00", "01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16", "17", "18"} {
		if report.TopTracks[i].Name != want || report.TopArtists[i].Name != want || report.TopAlbums[i].Name != want || report.TopGenres[i].Name != want {
			t.Errorf("rank %d: expected %q in all rankings", i+1, want)
		}
	}
}
