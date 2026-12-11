package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // WASM has no access to the host's zoneinfo files.

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

const onLoadScheduleID = "on-load"

type refreshSettings struct {
	IngestURL   string
	IngestToken string
	Location    *time.Location
	Year        int
	StartUnix   int64
	EndUnix     int64 // Exclusive.
}

func fetchScrobbles(getPage func(string, host.ScrobbleOptions) ([]host.ScrobbleRef, *host.ScrobbleOptions, error), username string, startUnix, endUnix int64) ([]host.ScrobbleRef, error) {
	if endUnix <= startUnix {
		return nil, nil
	}
	options := host.ScrobbleOptions{
		FromTimestamp: new(startUnix),
		ToTimestamp:   new(endUnix - 1),
	}
	var scrobbles []host.ScrobbleRef
	for {
		page, next, err := getPage(username, options)
		if err != nil {
			return nil, fmt.Errorf("fetch scrobbles for %q: %w", username, err)
		}
		scrobbles = append(scrobbles, page...)
		if next == nil {
			return scrobbles, nil
		}
		options = *next
	}
}

func resolveTracks(match func([]types.SongRef, host.MatchOptions) ([]*types.Track, error), username string, scrobbles []host.ScrobbleRef) (map[string]*types.Track, error) {
	if username == "" {
		return nil, errors.New("resolve scrobbled tracks: missing listener username")
	}
	tracks := make(map[string]*types.Track)
	for _, scrobble := range scrobbles {
		id := scrobble.MediaFileID
		if _, seen := tracks[id]; seen {
			continue
		}
		matches, err := match([]types.SongRef{{ID: id}}, host.MatchOptions{Username: username})
		if err != nil {
			return nil, fmt.Errorf("resolve media file %q for %q: %w", id, username, err)
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("resolve media file %q for %q: expected one Matcher result, got %d", id, username, len(matches))
		}
		tracks[id] = matches[0]
	}
	return tracks, nil
}

func resolveRefresh(getConfig func(string) (string, bool), scheduleID string, started time.Time) (refreshSettings, error) {
	config := func(key string) string {
		value, _ := getConfig(key)
		return strings.TrimSpace(value)
	}

	ingestURL := config("ingest_url")
	endpoint, err := url.Parse(ingestURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return refreshSettings{}, errors.New("ingest_url must be a full HTTPS URL without user info or a fragment")
	}
	token := config("ingest_token")
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return refreshSettings{}, errors.New("ingest_token must contain a nonempty single-line token")
	}

	zone := cmp.Or(config("report_timezone"), "UTC")
	if zone == "Local" {
		return refreshSettings{}, errors.New("report_timezone must be an IANA timezone name")
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return refreshSettings{}, fmt.Errorf("load report_timezone: %w", err)
	}

	year := started.In(location).Year()
	if scheduleID == onLoadScheduleID {
		if override := config("report_year"); override != "" {
			parsed, err := strconv.Atoi(override)
			if err != nil || parsed < 1 || parsed > year {
				return refreshSettings{}, fmt.Errorf("report_year must be an integer between 1 and %d", year)
			}
			year = parsed
		}
	}

	start := time.Date(year, time.January, 1, 0, 0, 0, 0, location).Unix()
	cutoff := time.Date(year, time.December, 1, 0, 0, 0, 0, location).Unix()
	return refreshSettings{
		IngestURL:   ingestURL,
		IngestToken: token,
		Location:    location,
		Year:        year,
		StartUnix:   start,
		EndUnix:     min(cutoff, started.Unix()),
	}, nil
}
