package ingest

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
	"github.com/ninedraft/navidrome-wrapped/internal/reportwindow"
)

type reportUpload struct {
	Username      string     `json:"navidrome_username"`
	SchemaVersion int64      `json:"schema_version"`
	Year          int64      `json:"year"`
	GeneratedAt   time.Time  `json:"generated_at"`
	Report        reportBody `json:"report"`
}

func (upload *reportUpload) decode(data []byte) error {
	return json.Unmarshal(data, upload, json.RejectUnknownMembers(true))
}

type reportBody struct {
	Timezone                  string        `json:"timezone"`
	FirstPlay                 nullableTime  `json:"first_play"`
	TotalPlays                *int64        `json:"total_plays"`
	UniqueTracks              *int64        `json:"unique_tracks"`
	UnresolvedPlays           *int64        `json:"unresolved_plays"`
	MonthlyPlays              []*int64      `json:"monthly_plays"`
	MonthlyDurationMS         durationArray `json:"monthly_duration_ms"`
	MonthlyDurationKnownPlays durationArray `json:"monthly_duration_known_plays"`
	TopTracks                 []ranking     `json:"top_tracks"`
	TopArtists                []ranking     `json:"top_artists"`
	TopAlbums                 []ranking     `json:"top_albums"`
	TopGenres                 []ranking     `json:"top_genres"`
}

type nullableTime struct {
	value   *time.Time
	present bool
}

func (t *nullableTime) UnmarshalJSON(data []byte) error {
	t.present = true
	return json.Unmarshal(data, &t.value)
}

type ranking struct {
	Name               *string        `json:"name"`
	Plays              int64          `json:"plays"`
	DurationMS         optionalInt    `json:"duration_ms"`
	DurationKnownPlays optionalInt    `json:"duration_known_plays"`
	ArtistName         optionalString `json:"artist_name"`
	CoverBase64        optionalString `json:"cover_base64"`
	cover              *normalizedCover
}

type optionalInt struct {
	value   int64
	present bool
}

func (n *optionalInt) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errors.New("expected a JSON integer")
	}
	n.present = true
	return json.Unmarshal(data, &n.value)
}

type durationArray struct {
	values  []*int64
	present bool
}

func (a *durationArray) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errors.New("expected a duration array")
	}
	a.present = true
	return json.Unmarshal(data, &a.values)
}

type optionalString struct {
	value   string
	present bool
}

func (s *optionalString) UnmarshalJSON(data []byte) error {
	if data[0] != '"' {
		return errors.New("expected a JSON string")
	}
	if err := json.Unmarshal(data, &s.value); err != nil {
		return err
	}
	s.present = true
	return nil
}

type rankingGroup struct {
	kind    string
	entries []ranking
}

func (r reportBody) rankings() [4]rankingGroup {
	return [...]rankingGroup{
		{"track", r.TopTracks},
		{"artist", r.TopArtists},
		{"album", r.TopAlbums},
		{"genre", r.TopGenres},
	}
}

func (upload reportUpload) validate(now time.Time) error {
	if err := upload.validateEnvelope(now); err != nil {
		return err
	}
	r := upload.Report
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil || r.Timezone == "" || r.Timezone == "Local" {
		return errors.New("timezone must be an IANA timezone name")
	}
	if err := r.validateCounts(); err != nil {
		return err
	}
	if err := upload.validateMonths(loc); err != nil {
		return err
	}
	if err := r.validateDurations(); err != nil {
		return err
	}
	resolved := *r.TotalPlays - *r.UnresolvedPlays
	for _, group := range r.rankings() {
		isGenre := group.kind == "genre"
		if (!isGenre && group.entries == nil) || len(group.entries) > protocol.MaxRankingEntries {
			return fmt.Errorf("%s ranking must be an array of at most 20 entries", group.kind)
		}
		previous, remaining := resolved, resolved
		var genreNames map[string]struct{}
		if isGenre {
			genreNames = make(map[string]struct{}, len(group.entries))
		}
		for i, entry := range group.entries {
			if entry.Name == nil || entry.Plays < 1 || entry.Plays > previous || entry.Plays > remaining ||
				((group.kind == "artist" || isGenre) && (entry.ArtistName.present || entry.CoverBase64.present)) {
				return fmt.Errorf("invalid %s ranking entry %d", group.kind, i+1)
			}
			previous = entry.Plays
			if isGenre {
				name := strings.ToLower(strings.TrimSpace(*entry.Name))
				if _, found := genreNames[name]; name == "" || found {
					return fmt.Errorf("invalid or duplicate genre name at rank %d", i+1)
				}
				genreNames[name] = struct{}{}
			} else {
				remaining -= entry.Plays
			}
		}
	}

	return nil
}

func (upload reportUpload) validateMonths(loc *time.Location) error {
	r := upload.Report
	if !r.FirstPlay.present {
		return errors.New("first_play is required")
	}
	year := int(upload.Year)
	start, end := reportwindow.Bounds(year, loc, upload.GeneratedAt)
	var firstPlayMonth time.Month
	if firstPlay := r.FirstPlay.value; firstPlay != nil {
		firstPlayUnix := firstPlay.UnixMilli()
		if firstPlay.Nanosecond()%int(time.Millisecond) != 0 {
			return errors.New("first_play must have millisecond precision")
		}
		local := firstPlay.In(loc)
		if *r.TotalPlays == 0 || firstPlayUnix < start.UnixMilli() || firstPlayUnix >= end.UnixMilli() || local.Year() != year {
			return errors.New("first_play is outside the report window")
		}
		firstPlayMonth = local.Month()
	}

	if len(r.MonthlyPlays) != 12 || r.MonthlyPlays[11] == nil || *r.MonthlyPlays[11] != 0 {
		return errors.New("monthly_plays must have 12 entries with zero plays in December")
	}
	monthsInWindow := coveredMonths(year, start, end)
	remaining := *r.TotalPlays
	for i, plays := range r.MonthlyPlays {
		if plays == nil || *plays < 0 || *plays > remaining {
			return errors.New("monthly_plays must be nonnegative and sum to total_plays")
		}
		if *plays == 0 {
			continue
		}
		if !monthsInWindow[i] {
			return fmt.Errorf("monthly_plays has plays outside the report window in month %d", i+1)
		}
		if remaining == *r.TotalPlays && firstPlayMonth != 0 && firstPlayMonth != time.Month(i+1) {
			return errors.New("first_play must fall in the earliest nonzero monthly_plays bucket")
		}
		remaining -= *plays
	}
	if remaining != 0 {
		return errors.New("monthly_plays must sum to total_plays")
	}

	return nil
}

func (r reportBody) validateDurations() error {
	msArray, knownArray := r.MonthlyDurationMS, r.MonthlyDurationKnownPlays
	if msArray.present != knownArray.present {
		return errors.New("monthly duration arrays must occur together")
	}
	var totalMS, totalKnown int64
	if msArray.present {
		if len(msArray.values) != 12 || len(knownArray.values) != 12 {
			return errors.New("duration arrays must contain 12 integers")
		}
		for i, ms := range msArray.values {
			known := knownArray.values[i]
			if ms == nil || known == nil || !validDuration(*ms, *known, *r.MonthlyPlays[i]) || *ms > math.MaxInt64-totalMS || *known > math.MaxInt64-totalKnown {
				return fmt.Errorf("invalid duration in month %d", i+1)
			}
			totalMS += *ms
			totalKnown += *known
		}
	}
	for _, group := range r.rankings() {
		remainingMS, remainingKnown := totalMS, totalKnown
		for i, entry := range group.entries {
			ms, known := entry.DurationMS, entry.DurationKnownPlays
			if !ms.present && !known.present {
				continue
			}
			if group.kind == "artist" || group.kind == "genre" || !msArray.present || !ms.present || !known.present ||
				!validDuration(ms.value, known.value, entry.Plays) || ms.value > remainingMS || known.value > remainingKnown {
				return fmt.Errorf("invalid %s duration at rank %d", group.kind, i+1)
			}
			remainingMS -= ms.value
			remainingKnown -= known.value
		}
	}
	return nil
}

func validDuration(ms, known, plays int64) bool {
	return ms >= 0 && known >= 0 && known <= plays && (ms == 0) == (known == 0)
}

func (upload reportUpload) validateEnvelope(now time.Time) error {
	if strings.TrimSpace(upload.Username) == "" {
		return errors.New("navidrome_username is required")
	}
	generatedAt := upload.GeneratedAt.UnixMilli()
	if upload.SchemaVersion != 1 || upload.Year < 1 || upload.Year > 9999 ||
		generatedAt < 0 || generatedAt > 253402300799999 || upload.GeneratedAt.Nanosecond()%int(time.Millisecond) != 0 {
		return errors.New("invalid schema_version, year, or generated_at")
	}
	if upload.GeneratedAt.After(now.Add(5 * time.Minute)) {
		return errors.New("generated_at is more than five minutes ahead of server time")
	}
	return nil
}

func (r reportBody) validateCounts() error {
	if r.TotalPlays == nil || r.UniqueTracks == nil || r.UnresolvedPlays == nil ||
		*r.TotalPlays < 0 || *r.UniqueTracks < 0 || *r.UniqueTracks > *r.TotalPlays ||
		*r.UnresolvedPlays < 0 || *r.UnresolvedPlays > *r.TotalPlays {
		return errors.New("invalid total_plays, unique_tracks, or unresolved_plays")
	}
	return nil
}

func coveredMonths(year int, start, end time.Time) [12]bool {
	var covered [12]bool
	// Walk constant-offset spans because a timezone change can skip or repeat a month boundary.
	for start.Before(end) {
		_, spanEnd := start.ZoneBounds()
		if spanEnd.IsZero() || end.Before(spanEnd) {
			spanEnd = end
		}
		last := spanEnd.Add(-time.Second).In(start.Location())
		firstMonth := (start.Year()-year)*12 + int(start.Month()) - 1
		lastMonth := (last.Year()-year)*12 + int(last.Month()) - 1
		for i := max(0, firstMonth); i <= min(lastMonth, len(covered)-1); i++ {
			covered[i] = true
		}
		start = spanEnd
	}
	return covered
}
