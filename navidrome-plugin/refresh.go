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
