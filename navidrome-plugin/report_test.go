package main_test

import (
	"encoding/json/v2"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestAggregateDuration(t *testing.T) {
	t.Parallel()
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "token", "report_timezone": "UTC"}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	plays := []host.ScrobbleRef{
		{MediaFileID: "known", SubmissionTime: settings.StartUnix},
		{MediaFileID: "known", SubmissionTime: settings.StartUnix},
		{MediaFileID: "unknown", SubmissionTime: settings.StartUnix},
		{MediaFileID: "missing", SubmissionTime: settings.StartUnix},
	}
	tracks := map[string]*types.Track{
		"known":   {ID: "a", AlbumID: "album", Duration: 1.2345},
		"unknown": {ID: "b", AlbumID: "album", Duration: math.Inf(1)},
	}
	report, err := wrapped.AggregateReportWithError(settings, plays, tracks)
	if err != nil {
		t.Fatal(err)
	}
	if report.MonthlyDurationMS[0] != 2470 || report.MonthlyDurationKnownPlays[0] != 2 || *report.TopAlbums[0].DurationMS != 2470 || *report.TopAlbums[0].DurationKnownPlays != 2 || report.UnresolvedPlays != 1 {
		t.Fatalf("unexpected duration report: %+v, album %+v", report, report.TopAlbums[0])
	}
	tracks["known"].Duration = 5e15
	if _, err := wrapped.AggregateReportWithError(settings, plays, tracks); err == nil {
		t.Fatal("expected overflow to fail aggregation")
	}
}

func TestAggregateDurationCoverage(t *testing.T) {
	t.Parallel()
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "token", "report_timezone": "Asia/Nicosia"}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	jan := settings.StartUnix
	feb := time.Date(2026, time.February, 1, 0, 0, 0, 0, settings.Location).Unix()
	tracks := map[string]*types.Track{
		"a":        {ID: "a", Title: "A", AlbumID: "one", Album: "One", Duration: 180},
		"b":        {ID: "b", Title: "B", AlbumID: "one", Album: "One", Duration: 240},
		"c":        {ID: "c", Title: "C", AlbumID: "two", Album: "Two", Duration: 1.2345},
		"no-album": {ID: "d", Title: "D", Duration: 0.0005},
		"invalid":  {ID: "e", Title: "E", AlbumID: "two", Album: "Two", Duration: math.NaN()},
	}
	tracks["alias"] = tracks["b"]
	plays := []host.ScrobbleRef{
		{MediaFileID: "a", SubmissionTime: jan}, {MediaFileID: "a", SubmissionTime: feb - 1},
		{MediaFileID: "a", SubmissionTime: feb}, {MediaFileID: "b", SubmissionTime: jan},
		{MediaFileID: "alias", SubmissionTime: feb}, {MediaFileID: "c", SubmissionTime: feb},
		{MediaFileID: "no-album", SubmissionTime: feb}, {MediaFileID: "invalid", SubmissionTime: feb},
		{MediaFileID: "missing", SubmissionTime: feb},
		{MediaFileID: "a", SubmissionTime: jan - 1}, {MediaFileID: "a", SubmissionTime: settings.EndUnix},
	}
	report, err := wrapped.AggregateReportWithError(settings, plays, tracks)
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalPlays != 9 || report.UniqueTracks != 7 || report.UnresolvedPlays != 1 ||
		report.MonthlyPlays != [12]int{3, 6} || report.MonthlyDurationMS != [12]int64{600000, 421236} ||
		report.MonthlyDurationKnownPlays != [12]int64{3, 4} {
		t.Errorf("unexpected monthly totals: %+v", report)
	}
	for _, tc := range []struct {
		kind string
		got  string
		want string
	}{
		{"tracks", mustJSON(t, report.TopTracks), `[{"name":"A","plays":3,"duration_ms":540000,"duration_known_plays":3},{"name":"B","plays":2,"duration_ms":480000,"duration_known_plays":2},{"name":"C","plays":1,"duration_ms":1235,"duration_known_plays":1},{"name":"D","plays":1,"duration_ms":1,"duration_known_plays":1},{"name":"E","plays":1,"duration_ms":0,"duration_known_plays":0}]`},
		{"albums", mustJSON(t, report.TopAlbums), `[{"name":"One","plays":5,"duration_ms":1020000,"duration_known_plays":5},{"name":"Two","plays":2,"duration_ms":1235,"duration_known_plays":1}]`},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %s; want %s", tc.kind, tc.got, tc.want)
		}
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAggregateInvalidDurations(t *testing.T) {
	t.Parallel()
	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "token", "report_timezone": "UTC"}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		duration float64
	}{
		{"zero", 0}, {"negative", -1}, {"rounds to zero", 0.0004},
		{"nan", math.NaN()}, {"positive infinity", math.Inf(1)}, {"negative infinity", math.Inf(-1)},
		{"too large", 1e20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			report, err := wrapped.AggregateReportWithError(settings, []host.ScrobbleRef{{MediaFileID: "a", SubmissionTime: settings.StartUnix}}, map[string]*types.Track{"a": {ID: "a", Title: "A", Duration: tc.duration}})
			if err != nil || report.TotalPlays != 1 || report.MonthlyDurationMS[0] != 0 || report.MonthlyDurationKnownPlays[0] != 0 || len(report.TopTracks) != 1 || *report.TopTracks[0].DurationKnownPlays != 0 {
				t.Errorf("report = %+v, error = %v; want one play with unknown duration", report, err)
			}
		})
	}
}

func TestAggregateReport(t *testing.T) {
	t.Parallel()

	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{
			"ingest_url": testIngestURL(), "ingest_token": "test-token",
			"report_timezone": "Asia/Nicosia",
		}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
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
		`"unique_tracks":4,"unresolved_plays":1,"monthly_plays":[3,2,0,0,0,0,0,0,0,0,0,0],"monthly_duration_ms":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[0,0,0,0,0,0,0,0,0,0,0,0],` +
		`"top_tracks":[{"name":"Song","artist_name":"Primary & Guest","plays":2,"duration_ms":0,"duration_known_plays":0},{"name":"Other","plays":2,"duration_ms":0,"duration_known_plays":0}],` +
		`"top_artists":[{"name":"Primary","plays":2}],"top_albums":[{"name":"Release","artist_name":"Various","plays":4,"duration_ms":0,"duration_known_plays":0}],` +
		`"top_genres":[{"name":"Rock","plays":4},{"name":"Alternative","plays":2}]}`
	got, err := json.Marshal(report)
	if err != nil || string(got) != want {
		t.Fatalf("report = %s, %v; want %s", got, err, want)
	}

	empty, err := json.Marshal(wrapped.AggregateReport(settings, nil, nil))
	want = `{"timezone":"Asia/Nicosia","first_play":null,"total_plays":0,"unique_tracks":0,"unresolved_plays":0,` +
		`"monthly_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_ms":[0,0,0,0,0,0,0,0,0,0,0,0],"monthly_duration_known_plays":[0,0,0,0,0,0,0,0,0,0,0,0],"top_tracks":[],"top_artists":[],"top_albums":[]}`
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

func TestAggregateReportCalendarBoundaries(t *testing.T) {
	t.Parallel()

	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "token", "report_timezone": "Asia/Nicosia"}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	plays := []host.ScrobbleRef{
		{MediaFileID: "outside", SubmissionTime: settings.StartUnix - 1},
		{MediaFileID: "missing", SubmissionTime: settings.StartUnix},
		{MediaFileID: "outside", SubmissionTime: settings.EndUnix},
		{MediaFileID: "missing", SubmissionTime: settings.EndUnix - 1},
	}
	for month := time.February; month <= time.November; month++ {
		// Local midnight belongs to the new month even when UTC is still in the previous month.
		instant := time.Date(2026, month, 1, 0, 0, 0, 0, settings.Location)
		plays = append(plays, host.ScrobbleRef{MediaFileID: "missing", SubmissionTime: instant.Unix()})
	}
	report := wrapped.AggregateReport(settings, plays, nil)
	want := [12]int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 0}
	if report.MonthlyPlays != want || report.TotalPlays != 12 || report.UnresolvedPlays != 12 || report.UniqueTracks != 1 {
		t.Errorf("unexpected monthly report: %+v; want months %v and 12 unresolved plays", report, want)
	}
	if report.FirstPlay == nil || report.FirstPlay.Unix() != settings.StartUnix || report.FirstPlay.In(settings.Location).Month() != time.January {
		t.Errorf("first play = %v; want inclusive local January 1", report.FirstPlay)
	}
	if len(report.TopTracks) != 0 || len(report.TopArtists) != 0 || len(report.TopAlbums) != 0 || len(report.TopGenres) != 0 {
		t.Errorf("unresolved-only report has rankings: %+v", report)
	}
}

func TestAggregateReportTieBreaksOnIDs(t *testing.T) {
	t.Parallel()

	settings, err := wrapped.ResolveRefresh(func(key string) (string, bool) {
		values := map[string]string{"ingest_url": testIngestURL(), "ingest_token": "token", "report_timezone": "UTC"}
		value, ok := values[key]
		return value, ok
	}, 2026, time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	plays := []host.ScrobbleRef{
		{MediaFileID: "b", SubmissionTime: settings.StartUnix},
		{MediaFileID: "a", SubmissionTime: settings.StartUnix},
	}
	resolved := map[string]*types.Track{
		"a": {ID: "a", Title: "Zulu", AlbumID: "a", Album: "Zulu", Genres: []string{" zulu | ALPHA | alpha "}, Participants: []types.ArtistRef{{ID: "a", Name: "Zulu", Role: "artist"}}},
		"b": {ID: "b", Title: "Alpha", AlbumID: "b", Album: "Alpha", Genres: []string{"Zulu | alpha"}, Participants: []types.ArtistRef{{ID: "b", Name: "Alpha", Role: "artist"}}},
	}
	report := wrapped.AggregateReport(settings, plays, resolved)
	if len(report.TopTracks) != 2 || len(report.TopArtists) != 2 || len(report.TopAlbums) != 2 {
		t.Fatalf("expected two tracks, artists and albums: %+v", report)
	}
	for kind, names := range map[string][]string{
		"tracks":  {report.TopTracks[0].Name, report.TopTracks[1].Name},
		"artists": {report.TopArtists[0].Name, report.TopArtists[1].Name},
		"albums":  {report.TopAlbums[0].Name, report.TopAlbums[1].Name},
	} {
		if names[0] != "Zulu" || names[1] != "Alpha" {
			t.Errorf("%s order = %v; want ID order [Zulu Alpha]", kind, names)
		}
	}
	if len(report.TopGenres) != 2 || report.TopGenres[0].Name != "alpha" || report.TopGenres[0].Plays != 2 || report.TopGenres[1].Name != "Zulu" || report.TopGenres[1].Plays != 2 {
		t.Errorf("genres = %+v; want alpha and Zulu with 2 plays each", report.TopGenres)
	}
}
