package ingest

import (
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

type reportUpload struct {
	Username        string     `json:"navidrome_username"`
	SchemaVersion   int64      `json:"schema_version"`
	Year            int64      `json:"year"`
	GeneratedAtUnix *int64     `json:"generated_at_unix"`
	Report          reportBody `json:"report"`
}

type reportBody struct {
	Timezone        string         `json:"timezone"`
	FirstPlayUnix   jsontext.Value `json:"first_play_unix"`
	TotalPlays      *int64         `json:"total_plays"`
	UniqueTracks    *int64         `json:"unique_tracks"`
	UnresolvedPlays *int64         `json:"unresolved_plays"`
	MonthlyPlays    []*int64       `json:"monthly_plays"`
	TopTracks       []ranking      `json:"top_tracks"`
	TopArtists      []ranking      `json:"top_artists"`
	TopAlbums       []ranking      `json:"top_albums"`
}

type ranking struct {
	Name        *string        `json:"name"`
	Plays       int64          `json:"plays"`
	ArtistName  optionalString `json:"artist_name"`
	CoverBase64 optionalString `json:"cover_base64"` // shortcut: accept the field until cover storage is implemented
}

type optionalString struct{ sql.NullString }

func (s *optionalString) UnmarshalJSON(data []byte) error {
	if data[0] != '"' {
		return errors.New("expected a JSON string")
	}
	if err := json.Unmarshal(data, &s.String); err != nil {
		return err
	}
	s.Valid = true
	return nil
}

type rankingGroup struct {
	kind    string
	entries []ranking
}

func (r reportBody) rankings() [3]rankingGroup {
	return [...]rankingGroup{
		{"track", r.TopTracks},
		{"artist", r.TopArtists},
		{"album", r.TopAlbums},
	}
}

func (upload reportUpload) validate() (db.UpsertReportParams, error) {
	var row db.UpsertReportParams
	if strings.TrimSpace(upload.Username) == "" {
		return row, errors.New("navidrome_username is required")
	}
	if upload.SchemaVersion != 1 || upload.Year < 1 || upload.Year > 9999 ||
		upload.GeneratedAtUnix == nil || *upload.GeneratedAtUnix < 0 || *upload.GeneratedAtUnix > 253402300799999 {
		return row, errors.New("invalid schema_version, year, or generated_at_unix")
	}
	r := upload.Report
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil || r.Timezone == "" || r.Timezone == "Local" {
		return row, errors.New("timezone must be an IANA timezone name")
	}
	if r.TotalPlays == nil || r.UniqueTracks == nil || r.UnresolvedPlays == nil ||
		*r.TotalPlays < 0 || *r.UniqueTracks < 0 || *r.UniqueTracks > *r.TotalPlays ||
		*r.UnresolvedPlays < 0 || *r.UnresolvedPlays > *r.TotalPlays {
		return row, errors.New("invalid total_plays, unique_tracks, or unresolved_plays")
	}

	var firstPlay *int64
	if len(r.FirstPlayUnix) == 0 || json.Unmarshal(r.FirstPlayUnix, &firstPlay) != nil {
		return row, errors.New("first_play_unix must be an integer or null")
	}
	if firstPlay != nil {
		year := int(upload.Year)
		start := time.Date(year, time.January, 1, 0, 0, 0, 0, loc).UnixMilli()
		cutoff := time.Date(year, time.December, 1, 0, 0, 0, 0, loc).UnixMilli()
		end := min(cutoff, *upload.GeneratedAtUnix/1000*1000)
		if *r.TotalPlays == 0 || *firstPlay < start || *firstPlay >= end {
			return row, errors.New("first_play_unix is outside the report window")
		}
		row.FirstPlayUnix = sql.NullInt64{Int64: *firstPlay, Valid: true}
	}

	if len(r.MonthlyPlays) != 12 || r.MonthlyPlays[11] == nil || *r.MonthlyPlays[11] != 0 {
		return row, errors.New("monthly_plays must have 12 entries with zero plays in December")
	}
	remaining := *r.TotalPlays
	for _, plays := range r.MonthlyPlays {
		if plays == nil || *plays < 0 || *plays > remaining {
			return row, errors.New("monthly_plays must be nonnegative and sum to total_plays")
		}
		remaining -= *plays
	}
	if remaining != 0 {
		return row, errors.New("monthly_plays must sum to total_plays")
	}

	resolved := *r.TotalPlays - *r.UnresolvedPlays
	for _, group := range r.rankings() {
		if group.entries == nil || len(group.entries) > 20 {
			return row, fmt.Errorf("%s ranking must be an array of at most 20 entries", group.kind)
		}
		previous, remaining := resolved, resolved
		for i, entry := range group.entries {
			if entry.Name == nil || entry.Plays < 1 || entry.Plays > previous || entry.Plays > remaining ||
				(group.kind == "artist" && (entry.ArtistName.Valid || entry.CoverBase64.Valid)) {
				return row, fmt.Errorf("invalid %s ranking entry %d", group.kind, i+1)
			}
			previous = entry.Plays
			remaining -= entry.Plays
		}
	}

	row.Year = upload.Year
	row.SchemaVersion = upload.SchemaVersion
	row.GeneratedAtUnix = *upload.GeneratedAtUnix
	row.Timezone = r.Timezone
	row.TotalPlays = *r.TotalPlays
	row.UniqueTracks = *r.UniqueTracks
	row.UnresolvedPlays = *r.UnresolvedPlays
	return row, nil
}
