package main

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

type reportBody struct {
	Timezone        string     `json:"timezone"`
	FirstPlay       *time.Time `json:"first_play"`
	TotalPlays      int        `json:"total_plays"`
	UniqueTracks    int        `json:"unique_tracks"`
	UnresolvedPlays int        `json:"unresolved_plays"`
	MonthlyPlays    [12]int    `json:"monthly_plays"`
	TopTracks       []ranking  `json:"top_tracks"`
	TopArtists      []ranking  `json:"top_artists"`
	TopAlbums       []ranking  `json:"top_albums"`
	TopGenres       []ranking  `json:"top_genres,omitempty"`
}

type ranking struct {
	id          string
	Name        string `json:"name"`
	ArtistName  string `json:"artist_name,omitempty"`
	Plays       int    `json:"plays"`
	CoverBase64 string `json:"cover_base64,omitempty"`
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

func (counts rankingCounts) top() []ranking {
	entries := slices.SortedFunc(maps.Values(counts), func(a, b ranking) int {
		return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(a.id, b.id))
	})
	return entries[:min(20, len(entries))]
}

func aggregateReport(settings refreshSettings, scrobbles []host.ScrobbleRef, resolved map[string]*types.Track) reportBody {
	report := reportBody{Timezone: settings.Location.String()}
	seen := make(map[string]struct{})
	tracks, artists, albums := make(rankingCounts), make(rankingCounts), make(rankingCounts)
	genres := make(rankingCounts)
	seenGenres := make(map[string]struct{})
	for _, scrobble := range scrobbles {
		if scrobble.SubmissionTime < settings.StartUnix || scrobble.SubmissionTime >= settings.EndUnix {
			continue
		}
		played := time.Unix(scrobble.SubmissionTime, 0).UTC()
		if report.FirstPlay == nil || played.Before(*report.FirstPlay) {
			report.FirstPlay = new(played)
		}
		report.TotalPlays++
		report.MonthlyPlays[played.In(settings.Location).Month()-1]++
		seen[scrobble.MediaFileID] = struct{}{}

		track := resolved[scrobble.MediaFileID]
		if track == nil {
			report.UnresolvedPlays++
			continue
		}
		tracks.count(track.ID, track.Title, track.Artist)
		albums.count(track.AlbumID, track.Album, track.AlbumArtist)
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
	return report
}
