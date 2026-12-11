package main_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestFetchScrobbles(t *testing.T) {
	t.Parallel()

	const username = "listener"
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
	cutoff := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC).Unix()
	first := host.ScrobbleOptions{FromTimestamp: new(start), ToTimestamp: new(cutoff - 1)}
	next := host.ScrobbleOptions{FromTimestamp: new(cutoff - 1), ToTimestamp: new(cutoff - 1), Offset: 1}
	plays := []host.ScrobbleRef{
		{ID: 1, MediaFileID: "track", SubmissionTime: cutoff - 1},
		{ID: 2, MediaFileID: "track", SubmissionTime: cutoff - 1},
	}
	pageErr := errors.New("history unavailable")
	type page struct {
		options host.ScrobbleOptions
		plays   []host.ScrobbleRef
		next    *host.ScrobbleOptions
		err     error
	}
	tests := []struct {
		name  string
		end   int64
		pages []page
		want  []host.ScrobbleRef
		err   error
	}{
		{"all pages", cutoff, []page{{first, plays[:1], &next, nil}, {next, plays[1:], nil, nil}}, plays, nil},
		{"empty history", cutoff, []page{{options: first}}, nil, nil},
		{"failed second page", cutoff, []page{{first, plays[:1], &next, nil}, {options: next, err: pageErr}}, nil, pageErr},
		{"empty window", start, nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			getPage := func(user string, options host.ScrobbleOptions) ([]host.ScrobbleRef, *host.ScrobbleOptions, error) {
				if calls >= len(tt.pages) {
					t.Fatalf("unexpected page request %d", calls+1)
				}
				page := tt.pages[calls]
				calls++
				if user != username || !reflect.DeepEqual(options, page.options) {
					t.Fatalf("page %d: unexpected request for %q with options %+v", calls, user, options)
				}
				return page.plays, page.next, page.err
			}
			got, err := wrapped.FetchScrobbles(getPage, username, start, tt.end)
			if !errors.Is(err, tt.err) || !slices.Equal(got, tt.want) {
				t.Errorf("got plays %v and error %v, want plays %v and error %v", got, err, tt.want, tt.err)
			}
			if calls != len(tt.pages) {
				t.Errorf("requested %d pages, want %d", calls, len(tt.pages))
			}
		})
	}
}
