package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // WASM has no access to the host's zoneinfo files.

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	"github.com/ninedraft/navidrome-wrapped/internal/reportwindow"
)

const onLoadScheduleID = "on-load"
const matcherBatchSize = 100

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
	var songs []types.SongRef
	for _, scrobble := range scrobbles {
		id := scrobble.MediaFileID
		if _, seen := tracks[id]; seen {
			continue
		}
		tracks[id] = nil
		songs = append(songs, types.SongRef{ID: id})
	}
	for batch := range slices.Chunk(songs, matcherBatchSize) {
		matches, err := match(batch, host.MatchOptions{Username: username})
		if err != nil {
			return nil, fmt.Errorf("resolve media file batch starting at %q for %q: %w", batch[0].ID, username, err)
		}
		if len(matches) != len(batch) {
			return nil, fmt.Errorf("resolve media file batch starting at %q for %q: expected %d Matcher results, got %d", batch[0].ID, username, len(batch), len(matches))
		}
		for i, song := range batch {
			tracks[song.ID] = matches[i]
		}
	}
	return tracks, nil
}

func trimmedConfig(getConfig func(string) (string, bool), key string) string {
	value, _ := getConfig(key)
	return strings.TrimSpace(value)
}

func reportLocation(getConfig func(string) (string, bool)) (*time.Location, error) {
	zone := cmp.Or(trimmedConfig(getConfig, "report_timezone"), "UTC")
	if zone == "Local" {
		return nil, errors.New("report_timezone must be an IANA timezone name")
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, errors.New("report_timezone must be a valid IANA timezone name")
	}
	return location, nil
}

func selectReportYear(getConfig func(string) (string, bool), scheduleID string, now time.Time) (int, error) {
	location, err := reportLocation(getConfig)
	if err != nil {
		return 0, err
	}
	year := now.In(location).Year()
	if scheduleID == onLoadScheduleID {
		if override := trimmedConfig(getConfig, "report_year"); override != "" {
			parsed, err := strconv.Atoi(override)
			if err != nil || parsed < 1 || parsed > year {
				return 0, fmt.Errorf("report_year must be an integer between 1 and %d", year)
			}
			year = parsed
		}
	}
	return year, nil
}

func resolveRefresh(getConfig func(string) (string, bool), year int, started time.Time) (refreshSettings, error) {
	ingestURL := trimmedConfig(getConfig, "ingest_url")
	endpoint, err := url.Parse(ingestURL)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || strings.Contains(ingestURL, "#") {
		return refreshSettings{}, errors.New("ingest_url must be a full URL without user info or a fragment")
	}
	hostname := endpoint.Hostname()
	if synology && ((endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		(hostname != "127.0.0.1" && hostname != "::1")) {
		return refreshSettings{}, errors.New("ingest_url must use HTTP or HTTPS with 127.0.0.1 or [::1]")
	}
	if !synology && endpoint.Scheme != "https" {
		return refreshSettings{}, errors.New("ingest_url must use HTTPS")
	}
	token := trimmedConfig(getConfig, "ingest_token")
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return refreshSettings{}, errors.New("ingest_token must contain a nonempty single-line token")
	}

	location, err := reportLocation(getConfig)
	if err != nil {
		return refreshSettings{}, err
	}
	if year < 1 || year > started.In(location).Year() {
		return refreshSettings{}, errors.New("refresh year is outside the report calendar")
	}

	start, end := reportwindow.Bounds(year, location, started)
	return refreshSettings{
		IngestURL:   ingestURL,
		IngestToken: token,
		Location:    location,
		Year:        year,
		StartUnix:   start.Unix(),
		EndUnix:     end.Unix(),
	}, nil
}
