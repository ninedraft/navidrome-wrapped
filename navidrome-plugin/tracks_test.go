package main_test

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	wrapped "github.com/ninedraft/navidrome-wrapped/navidrome-plugin"
)

func TestResolveTracks(t *testing.T) {
	t.Parallel()

	track := &types.Track{ID: "track", Title: "Song"}
	plays := []host.ScrobbleRef{
		{MediaFileID: "track"}, {MediaFileID: "missing"},
		{MediaFileID: "track"}, {MediaFileID: "missing"},
	}
	for _, tt := range []struct {
		username string
		match    *types.Track
	}{
		{"alice", track},
		{"bob", nil},
	} {
		t.Run(tt.username, func(t *testing.T) {
			t.Parallel()

			var requested []string
			match := func(songs []types.SongRef, opts host.MatchOptions) ([]*types.Track, error) {
				if len(songs) != 2 || opts.Username != tt.username {
					t.Fatalf("unexpected Matcher request for %q with songs %+v", opts.Username, songs)
				}
				for _, song := range songs {
					requested = append(requested, song.ID)
				}
				return []*types.Track{tt.match, nil}, nil
			}
			got, err := wrapped.ResolveTracks(match, tt.username, plays)
			want := map[string]*types.Track{"track": tt.match, "missing": nil}
			if err != nil || !maps.Equal(got, want) {
				t.Fatalf("got tracks %v and error %v, want %v", got, err, want)
			}
			if !slices.Equal(requested, []string{"track", "missing"}) {
				t.Errorf("unexpected lookup sequence %v", requested)
			}
		})
	}
}

func TestResolveTracksLookupFailure(t *testing.T) {
	t.Parallel()

	lookupErr := errors.New("Matcher unavailable")
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"host error", lookupErr},
		{"missing result slot", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			plays := make([]host.ScrobbleRef, 201)
			for i := range plays {
				plays[i].MediaFileID = strconv.Itoa(i)
			}
			match := func(songs []types.SongRef, _ host.MatchOptions) ([]*types.Track, error) {
				if len(songs) > 100 {
					t.Fatalf("Matcher request exceeded 100 IDs: %d", len(songs))
				}
				switch songs[0].ID {
				case "0":
					return make([]*types.Track, len(songs)), nil
				case "100":
					return nil, tt.err
				default:
					t.Fatalf("requested %q after lookup failure", songs[0].ID)
					return nil, nil
				}
			}
			got, err := wrapped.ResolveTracks(match, "listener", plays)
			if got != nil || err == nil || (tt.err != nil && !errors.Is(err, tt.err)) {
				t.Errorf("got tracks %v and error %v, want a failed scan with no tracks", got, err)
			}
		})
	}
}

func TestResolveTracksRequiresListener(t *testing.T) {
	t.Parallel()

	match := func([]types.SongRef, host.MatchOptions) ([]*types.Track, error) {
		t.Fatal("requested an unscoped match")
		return nil, nil
	}
	if _, err := wrapped.ResolveTracks(match, "", []host.ScrobbleRef{{MediaFileID: "track"}}); err == nil {
		t.Error("expected an error for an empty username")
	}
}
