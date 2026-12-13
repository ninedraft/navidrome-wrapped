package reportwindow_test

import (
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/reportwindow"
)

func TestBounds(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, zone, collection, start, end string
		year                               int
	}{
		{"UTC full year", "UTC", "2026-12-15T00:00:00Z", "2026-01-01T00:00:00Z", "2026-12-01T00:00:00Z", 2026},
		{"collection second", "Asia/Nicosia", "2026-03-29T01:30:00.999Z", "2025-12-31T22:00:00Z", "2026-03-29T01:30:00Z", 2026},
		{"local December cutoff", "America/New_York", "2026-12-01T06:00:00Z", "2026-01-01T05:00:00Z", "2026-12-01T05:00:00Z", 2026},
		{"historical offset change", "America/Asuncion", "2000-12-15T00:00:00Z", "2000-01-01T03:00:00Z", "2000-12-01T03:00:00Z", 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			parse := func(value string) time.Time {
				t.Helper()
				parsed, err := time.Parse(time.RFC3339Nano, value)
				if err != nil {
					t.Fatal(err)
				}
				return parsed
			}
			start, end := reportwindow.Bounds(tc.year, loc, parse(tc.collection))
			if !start.Equal(parse(tc.start)) || !end.Equal(parse(tc.end)) {
				t.Errorf("Bounds = [%s, %s), want [%s, %s)", start, end, tc.start, tc.end)
			}
		})
	}
}
