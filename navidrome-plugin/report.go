package main

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
)

type reportBody struct {
	Timezone                  string     `json:"timezone"`
	FirstPlay                 *time.Time `json:"first_play"`
	TotalPlays                int        `json:"total_plays"`
	UniqueTracks              int        `json:"unique_tracks"`
	UnresolvedPlays           int        `json:"unresolved_plays"`
	MonthlyPlays              [12]int    `json:"monthly_plays"`
	MonthlyDurationMS         [12]int64  `json:"monthly_duration_ms"`
	MonthlyDurationKnownPlays [12]int64  `json:"monthly_duration_known_plays"`
	TopTracks                 []ranking  `json:"top_tracks"`
	TopArtists                []ranking  `json:"top_artists"`
	TopAlbums                 []ranking  `json:"top_albums"`
	TopGenres                 []ranking  `json:"top_genres,omitempty"`
}

type ranking struct {
	id                 string
	Name               string `json:"name"`
	ArtistName         string `json:"artist_name,omitempty"`
	Plays              int    `json:"plays"`
	CoverBase64        string `json:"cover_base64,omitempty"`
	DurationMS         *int64 `json:"duration_ms,omitempty"`
	DurationKnownPlays *int64 `json:"duration_known_plays,omitempty"`
}

type rankingCounts map[string]ranking

func (counts rankingCounts) count(id, name, artistName string) {
	if id == "" {
		return
	}
	entry, found := counts[id]
	if !found {
		entry = ranking{id: id, Name: name, ArtistName: artistName}
	}
	entry.Plays++
	counts[id] = entry
}

func (counts rankingCounts) countDuration(id, name, artistName string, duration int64) error {
	if id == "" {
		return nil
	}
	counts.count(id, name, artistName)
	entry := counts[id]
	if entry.DurationMS == nil {
		entry.DurationMS = new(int64(0))
		entry.DurationKnownPlays = new(int64(0))
	}
	if duration > math.MaxInt64-*entry.DurationMS {
		return fmt.Errorf("duration overflow for %q", id)
	}
	*entry.DurationMS += duration
	if duration > 0 {
		*entry.DurationKnownPlays++
	}
	counts[id] = entry
	return nil
}

func durationMillis(seconds float64) int64 {
	millis := math.Round(seconds * 1000)
	if math.IsNaN(millis) || millis < 1 || millis >= 0x1p63 {
		return 0
	}
	return int64(millis)
}

func (counts rankingCounts) top() []ranking {
	entries := slices.SortedFunc(maps.Values(counts), func(a, b ranking) int {
		return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(a.id, b.id))
	})
	return entries[:min(protocol.MaxRankingEntries, len(entries))]
}

func aggregateReport(settings refreshSettings, scrobbles []host.ScrobbleRef, resolved map[string]*types.Track) (reportBody, error) {
	report := reportBody{Timezone: settings.Location.String()}
	seen := make(map[string]struct{})
	tracks, artists, albums := make(rankingCounts), make(rankingCounts), make(rankingCounts)
	genres := make(rankingCounts)
	seenGenres := make(map[string]struct{})
	var totalDuration int64
	for _, scrobble := range scrobbles {
		if scrobble.SubmissionTime < settings.StartUnix || scrobble.SubmissionTime >= settings.EndUnix {
			continue
		}
		played := time.Unix(scrobble.SubmissionTime, 0).UTC()
		if report.FirstPlay == nil || played.Before(*report.FirstPlay) {
			report.FirstPlay = new(played)
		}
		report.TotalPlays++
		month := played.In(settings.Location).Month() - 1
		report.MonthlyPlays[month]++
		seen[scrobble.MediaFileID] = struct{}{}

		track := resolved[scrobble.MediaFileID]
		if track == nil {
			report.UnresolvedPlays++
			continue
		}
		duration := durationMillis(track.Duration)
		if duration > math.MaxInt64-totalDuration {
			return reportBody{}, fmt.Errorf("total duration overflow")
		}
		totalDuration += duration
		if duration > math.MaxInt64-report.MonthlyDurationMS[month] {
			return reportBody{}, fmt.Errorf("monthly duration overflow for %s", played.In(settings.Location).Format("2006-01"))
		}
		report.MonthlyDurationMS[month] += duration
		if duration > 0 {
			report.MonthlyDurationKnownPlays[month]++
		}
		if err := tracks.countDuration(track.ID, track.Title, track.Artist, duration); err != nil {
			return reportBody{}, fmt.Errorf("aggregate track: %w", err)
		}
		if err := albums.countDuration(track.AlbumID, track.Album, track.AlbumArtist, duration); err != nil {
			return reportBody{}, fmt.Errorf("aggregate album: %w", err)
		}
		clear(seenGenres)
		for _, tag := range track.Genres {
			for value := range strings.SplitSeq(tag, "|") {
				name := strings.TrimSpace(value)
				id := strings.ToLower(name)
				if _, seen := seenGenres[id]; seen || id == "" || id == "na" || id == "n/a" {
					continue
				}
				seenGenres[id] = struct{}{}
				genres.count(id, name, "")
			}
		}
		for _, participant := range track.Participants {
			if participant.Role == "artist" {
				artists.count(participant.ID, participant.Name, "")
				break
			}
		}
	}
	report.UniqueTracks = len(seen)
	report.TopTracks = tracks.top()
	report.TopArtists = artists.top()
	report.TopAlbums = albums.top()
	report.TopGenres = genres.top()
	return report, nil
}
