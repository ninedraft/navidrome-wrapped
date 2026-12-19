package reports

import (
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"time"
)

func RenderPublicDemoForTest(out io.Writer, art fs.FS) error {
	const trackDurationMS int64 = 196_000
	monthly := [12]int64{34, 58, 77, 128, 95, 141, 163, 205, 172, 111, 100}
	var monthlyDuration [12]int64
	var total int64
	for i, plays := range monthly {
		total += plays
		monthlyDuration[i] = plays * trackDurationMS
	}

	data := snapshot{
		Year:        2025,
		GeneratedAt: time.Date(2025, time.December, 1, 4, 0, 0, 0, time.UTC),
		Report: report{
			Timezone:                  "UTC",
			TotalPlays:                total,
			MonthlyPlays:              monthly,
			MonthlyDurationMS:         &monthlyDuration,
			MonthlyDurationKnownPlays: &monthly,
			TopGenres: []ranking{
				{Name: "Electronic", Plays: 882, Rank: 1},
				{Name: "Ambient", Plays: 402, Rank: 2},
			},
		},
	}
	tracks := []struct {
		artist, track, album, art string
		plays                     int64
	}{
		{"Paper Satellites", "Signal at Dusk", "Afterlight Atlas", "afterlight.png", 638},
		{"Copper Weather", "Tidal Staircase", "Soft Currents", "soft-currents.png", 402},
		{"The Static Orchard", "Windows in the Rain", "Room Tones", "room-tones.png", 244},
	}
	data.Report.UniqueTracks = int64(len(tracks))
	covers := make(map[string]template.URL, len(tracks))
	for i, track := range tracks {
		png, err := fs.ReadFile(art, track.art)
		if err != nil {
			return fmt.Errorf("read demo cover %s: %w", track.art, err)
		}
		// Encode only the checked-in demo artwork as a data URL.
		covers[track.art] = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
		entry := ranking{
			Name:               track.track,
			ArtistName:         new(track.artist),
			Plays:              track.plays,
			DurationMS:         new(track.plays * trackDurationMS),
			DurationKnownPlays: new(track.plays),
			Rank:               int64(i + 1),
			CoverDigest:        track.art,
		}
		data.Report.TopTracks = append(data.Report.TopTracks, entry)
		entry.Name = track.album
		data.Report.TopAlbums = append(data.Report.TopAlbums, entry)
		data.Report.TopArtists = append(data.Report.TopArtists, ranking{Name: track.artist, Plays: track.plays, Rank: entry.Rank})
	}
	return overview.Execute(out, overviewPage{snapshot: data, Period: overviewPeriodFor(data), DemoCovers: covers})
}
