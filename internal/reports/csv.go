package reports

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func writeCSV(w io.Writer, data snapshot) error {
	firstPlay := ""
	if data.Report.FirstPlay != nil {
		firstPlay = strconv.FormatInt(data.Report.FirstPlay.UnixMilli(), 10)
	}
	r := data.Report
	rows := [][]string{
		{"section", "key", "value", "rank", "name", "artist_name", "plays"},
		{"report", "schema_version", strconv.FormatInt(data.SchemaVersion, 10), "", "", "", ""},
		{"report", "listener_uuid", data.ListenerUUID, "", "", "", ""},
		{"report", "year", strconv.FormatInt(data.Year, 10), "", "", "", ""},
		{"report", "generated_at_unix", strconv.FormatInt(data.GeneratedAt.UnixMilli(), 10), "", "", "", ""},
		{"report", "timezone", r.Timezone, "", "", "", ""},
		{"report", "first_play_unix", firstPlay, "", "", "", ""},
		{"report", "total_plays", strconv.FormatInt(r.TotalPlays, 10), "", "", "", ""},
		{"report", "unique_tracks", strconv.FormatInt(r.UniqueTracks, 10), "", "", "", ""},
		{"report", "unresolved_plays", strconv.FormatInt(r.UnresolvedPlays, 10), "", "", "", ""},
	}
	for i, plays := range r.MonthlyPlays {
		rows = append(rows, []string{"month", strconv.Itoa(i + 1), "", "", "", "", strconv.FormatInt(plays, 10)})
	}
	for _, group := range []struct {
		kind    string
		entries []ranking
	}{
		{"track", r.TopTracks},
		{"artist", r.TopArtists},
		{"album", r.TopAlbums},
		{"genre", r.TopGenres},
	} {
		for _, entry := range group.entries {
			artist := ""
			if entry.ArtistName != nil {
				artist = csvText(*entry.ArtistName)
			}
			rows = append(rows, []string{
				group.kind, "", "", strconv.FormatInt(entry.Rank, 10), csvText(entry.Name), artist, strconv.FormatInt(entry.Plays, 10),
			})
		}
	}
	return csv.NewWriter(w).WriteAll(rows)
}

func csvText(value string) string {
	first, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(value, func(r rune) bool { return unicode.Is(unicode.Zs, r) }))
	if strings.ContainsRune("=+-@\t\r\n\x00＝＋－＠", first) {
		return "'" + value
	}
	return value
}
