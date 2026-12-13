package reports

import (
	"archive/zip"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func writeCSV(w io.Writer, data snapshot) error {
	r := data.Report
	rows := [][]string{{"section", "key", "value", "rank", "name", "artist_name", "plays"}}
	for _, row := range csvSummary(data) {
		rows = append(rows, []string{"report", row[0], row[1], "", "", "", ""})
	}
	for i, plays := range r.MonthlyPlays {
		rows = append(rows, []string{"month", strconv.Itoa(i + 1), "", "", "", "", strconv.FormatInt(plays, 10)})
	}
	for _, group := range r.csvRankings() {
		for _, entry := range group.entries {
			rows = append(rows, append([]string{group.kind, "", ""}, csvRankingRow(entry, true)...))
		}
	}
	return csv.NewWriter(w).WriteAll(rows)
}

func writeCSVZip(w io.Writer, data snapshot) error {
	r := data.Report
	months := [][]string{{"month", "plays", "duration_ms", "duration_known_plays"}}
	for i, plays := range r.MonthlyPlays {
		row := []string{strconv.Itoa(i + 1), strconv.FormatInt(plays, 10)}
		if r.MonthlyDurationMS != nil && r.MonthlyDurationKnownPlays != nil {
			row = append(row, strconv.FormatInt(r.MonthlyDurationMS[i], 10), strconv.FormatInt(r.MonthlyDurationKnownPlays[i], 10))
		} else {
			row = append(row, "", "")
		}
		months = append(months, row)
	}
	type file struct {
		name string
		rows [][]string
	}
	files := []file{
		{"summary.csv", append([][]string{{"key", "value"}}, csvSummary(data)...)},
		{"monthly_plays.csv", months},
	}
	for _, group := range r.csvRankings() {
		header := []string{"rank", "name"}
		if group.withArtist {
			header = append(header, "artist_name")
		}
		header = append(header, "plays")
		withDuration := group.kind == "track" || group.kind == "album"
		if withDuration {
			header = append(header, "duration_ms", "duration_known_plays")
		}
		rows := [][]string{header}
		for _, entry := range group.entries {
			row := csvRankingRow(entry, group.withArtist)
			if withDuration {
				ms, known := "", ""
				if entry.DurationMS != nil && entry.DurationKnownPlays != nil {
					ms, known = strconv.FormatInt(*entry.DurationMS, 10), strconv.FormatInt(*entry.DurationKnownPlays, 10)
				}
				row = append(row, ms, known)
			}
			rows = append(rows, row)
		}
		files = append(files, file{"top_" + group.kind + "s.csv", rows})
	}

	archive := zip.NewWriter(w)
	for _, file := range files {
		entry, err := archive.Create(file.name)
		if err != nil {
			return fmt.Errorf("create %s in CSV archive: %w", file.name, err)
		}
		if err := csv.NewWriter(entry).WriteAll(file.rows); err != nil {
			return fmt.Errorf("write %s in CSV archive: %w", file.name, err)
		}
	}
	if err := archive.Close(); err != nil {
		return fmt.Errorf("finish CSV archive: %w", err)
	}
	return nil
}

func csvSummary(data snapshot) [][]string {
	r := data.Report
	firstPlay := ""
	if r.FirstPlay != nil {
		firstPlay = strconv.FormatInt(r.FirstPlay.UnixMilli(), 10)
	}
	return [][]string{
		{"schema_version", strconv.FormatInt(data.SchemaVersion, 10)},
		{"listener_uuid", data.ListenerUUID},
		{"year", strconv.FormatInt(data.Year, 10)},
		{"generated_at_unix", strconv.FormatInt(data.GeneratedAt.UnixMilli(), 10)},
		{"timezone", r.Timezone},
		{"first_play_unix", firstPlay},
		{"total_plays", strconv.FormatInt(r.TotalPlays, 10)},
		{"unique_tracks", strconv.FormatInt(r.UniqueTracks, 10)},
		{"unresolved_plays", strconv.FormatInt(r.UnresolvedPlays, 10)},
	}
}

type csvRankingGroup struct {
	kind       string
	entries    []ranking
	withArtist bool
}

func (r report) csvRankings() [4]csvRankingGroup {
	return [4]csvRankingGroup{
		{"track", r.TopTracks, true},
		{"artist", r.TopArtists, false},
		{"album", r.TopAlbums, true},
		{"genre", r.TopGenres, false},
	}
}

func csvRankingRow(entry ranking, withArtist bool) []string {
	row := []string{strconv.FormatInt(entry.Rank, 10), csvText(entry.Name)}
	if withArtist {
		artist := ""
		if entry.ArtistName != nil {
			artist = csvText(*entry.ArtistName)
		}
		row = append(row, artist)
	}
	return append(row, strconv.FormatInt(entry.Plays, 10))
}

func csvText(value string) string {
	first, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(value, func(r rune) bool { return unicode.Is(unicode.Zs, r) }))
	if strings.ContainsRune("=+-@\t\r\n\x00＝＋－＠", first) {
		return "'" + value
	}
	return value
}
