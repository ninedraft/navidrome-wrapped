package main_test

import (
	"strings"
	"testing"
	"time"

	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestResolveRefreshWindow(t *testing.T) {
	t.Parallel()

	const start2026 = "2025-12-31T22:00:00Z"
	const cutoff2026 = "2026-11-30T22:00:00Z"
	tests := []struct {
		name, schedule, override, started string
		year                              int
		start, end                        string
	}{
		{"before cutoff", "nightly", "", "2026-11-30T21:59:59.999Z", 2026, start2026, "2026-11-30T21:59:59Z"},
		{"at cutoff", "nightly", "", cutoff2026, 2026, start2026, cutoff2026},
		{"after cutoff", "nightly", "", "2026-12-02T10:00:00Z", 2026, start2026, cutoff2026},
		{"local new year", "nightly", "", "2026-12-31T22:00:00.500Z", 2027, "2026-12-31T22:00:00Z", "2026-12-31T22:00:00Z"},
		{"on-load backfill", "on-load", "2024", cutoff2026, 2024, "2023-12-31T22:00:00Z", "2024-11-30T22:00:00Z"},
		{"nightly ignores override", "nightly", "2024", cutoff2026, 2026, start2026, cutoff2026},
		{"nightly ignores invalid override", "nightly", "oops", cutoff2026, 2026, start2026, cutoff2026},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			started, err := time.Parse(time.RFC3339, tt.started)
			if err != nil {
				t.Fatal(err)
			}
			config := pluginConfig{
				"ingest_url":      testIngestURL(),
				"ingest_token":    "shared-token",
				"report_timezone": "Asia/Nicosia",
				"report_year":     tt.override,
			}
			year, err := wrapped.SelectReportYear(config.get, tt.schedule, started)
			if err != nil {
				t.Fatal(err)
			}
			settings, err := wrapped.ResolveRefresh(config.get, year, started)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(settings.StartUnix, 0).UTC().Format(time.RFC3339)
			end := time.Unix(settings.EndUnix, 0).UTC().Format(time.RFC3339)
			if settings.Year != tt.year || start != tt.start || end != tt.end {
				t.Errorf("got year %d, window [%s, %s), want %d, [%s, %s)", settings.Year, start, end, tt.year, tt.start, tt.end)
			}
			if settings.Location.String() != config["report_timezone"] {
				t.Errorf("got timezone %s, want %s", settings.Location, config["report_timezone"])
			}
		})
	}
}

func TestResolveRefreshSettings(t *testing.T) {
	t.Parallel()

	started := time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)
	ingestURL := testIngestURL()
	const token = "shared-token"
	config := pluginConfig{"ingest_url": ingestURL, "ingest_token": token}
	settings, err := wrapped.ResolveRefresh(config.get, 2026, started)
	if err != nil {
		t.Fatal(err)
	}
	if settings.IngestURL != ingestURL || settings.IngestToken != token || settings.Location != time.UTC {
		t.Error("expected the configured ingest URL and token, with UTC as the default timezone")
	}

	tests := []struct {
		key, value string
	}{
		{"ingest_url", ""},
		{"ingest_url", "http://wrapped.example.com/api/v1/reports"},
		{"ingest_url", "https:/api/v1/reports"},
		{"ingest_url", "https://user:password@wrapped.example.com/api/v1/reports"},
		{"ingest_token", " "},
		{"ingest_token", "multiple\nlines"},
		{"report_timezone", "Unknown/Zone"},
		{"report_timezone", "Local"},
		{"report_year", "bad"},
		{"report_year", "0"},
		{"report_year", "2027"},
	}
	for _, tt := range tests {
		t.Run(tt.key+"/"+tt.value, func(t *testing.T) {
			t.Parallel()

			config := pluginConfig{"ingest_url": ingestURL, "ingest_token": token}
			config[tt.key] = tt.value
			year, err := wrapped.SelectReportYear(config.get, "on-load", started)
			if err == nil {
				_, err = wrapped.ResolveRefresh(config.get, year, started)
			}
			if err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("got %v, want an error for %s", err, tt.key)
			}
		})
	}
}

func TestResolveRefreshIngestURL(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		url                string
		standard, synology bool
	}{
		{"https://wrapped.example.com/api/v1/reports", true, false},
		{"https://127.0.0.1:8080/api/v1/reports", true, true},
		{"http://127.0.0.1/api/v1/reports", false, true},
		{"http://127.0.0.1:8080/api/v1/reports", false, true},
		{"http://[::1]/api/v1/reports", false, true},
		{"http://[::1]:8080/api/v1/reports", false, true},
		{"http://[127.0.0.1]:8080/api/v1/reports", false, false},
		{"http://::1/api/v1/reports", false, false},
		{"http://[::1%25lo]:8080/api/v1/reports", false, false},
		{"http://[::ffff:127.0.0.1]:8080/api/v1/reports", false, false},
		{"http://localhost:8080/api/v1/reports", false, false},
		{"http://192.168.0.2:8080/api/v1/reports", false, false},
		{"http://wrapped.example.com/api/v1/reports", false, false},
		{"http://user:password@127.0.0.1/api/v1/reports", false, false},
		{"http://127.0.0.1/api/v1/reports#private", false, false},
		{"https://127.0.0.1/api/v1/reports#", false, false},
		{"ftp://127.0.0.1/api/v1/reports", false, false},
	} {
		t.Run(tt.url, func(t *testing.T) {
			t.Parallel()
			config := pluginConfig{"ingest_url": tt.url, "ingest_token": "fixture-token"}
			_, err := wrapped.ResolveRefresh(config.get, 2026, time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC))
			want := tt.standard
			if wrapped.Synology {
				want = tt.synology
			}
			if (err == nil) != want {
				t.Fatalf("ingest URL accepted = %v, want %v (%v)", err == nil, want, err)
			}
			if err != nil && (strings.Contains(err.Error(), "password") || strings.Contains(err.Error(), "fixture-token")) {
				t.Fatal("URL validation exposed credentials")
			}
		})
	}
}

func testIngestURL() string {
	if wrapped.Synology {
		return "http://127.0.0.1:8080/api/v1/reports"
	}
	return "https://wrapped.example.com/api/v1/reports"
}

type pluginConfig map[string]string

func (c pluginConfig) get(key string) (string, bool) {
	value, ok := c[key]
	return value, ok
}
