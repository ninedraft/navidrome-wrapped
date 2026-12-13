package reports

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

type snapshot struct {
	SchemaVersion int64     `json:"schema_version"`
	ListenerUUID  string    `json:"listener_uuid"`
	Year          int64     `json:"year"`
	GeneratedAt   time.Time `json:"generated_at"`
	Report        report    `json:"report"`
}

type report struct {
	Timezone                  string     `json:"timezone"`
	FirstPlay                 *time.Time `json:"first_play"`
	TotalPlays                int64      `json:"total_plays"`
	UniqueTracks              int64      `json:"unique_tracks"`
	UnresolvedPlays           int64      `json:"unresolved_plays"`
	MonthlyPlays              [12]int64  `json:"monthly_plays"`
	MonthlyDurationMS         *[12]int64 `json:"monthly_duration_ms,omitzero"`
	MonthlyDurationKnownPlays *[12]int64 `json:"monthly_duration_known_plays,omitzero"`
	TopTracks                 []ranking  `json:"top_tracks"`
	TopArtists                []ranking  `json:"top_artists"`
	TopAlbums                 []ranking  `json:"top_albums"`
	TopGenres                 []ranking  `json:"top_genres,omitempty"`
}

type ranking struct {
	Name               string  `json:"name"`
	ArtistName         *string `json:"artist_name,omitzero"`
	Plays              int64   `json:"plays"`
	DurationMS         *int64  `json:"duration_ms,omitzero"`
	DurationKnownPlays *int64  `json:"duration_known_plays,omitzero"`
	Rank               int64   `json:"-"`
	CoverDigest        string  `json:"-"`
}

type source struct {
	pool     *sql.DB
	queries  *db.Queries
	identity *auth.Auth
}

func (s source) load(ctx context.Context, key db.GetReportParams) (snapshot, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot{}, fmt.Errorf("begin report read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)
	header, err := q.GetReport(ctx, key)
	if err != nil {
		return snapshot{}, fmt.Errorf("get report header: %w", err)
	}
	months, err := q.ListReportMonths(ctx, db.ListReportMonthsParams(key))
	if err != nil {
		return snapshot{}, fmt.Errorf("list report months: %w", err)
	}
	rankings, err := q.ListReportRankings(ctx, db.ListReportRankingsParams(key))
	if err != nil {
		return snapshot{}, fmt.Errorf("list report rankings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return snapshot{}, fmt.Errorf("finish report read: %w", err)
	}

	r := report{
		Timezone:        header.Timezone,
		TotalPlays:      header.TotalPlays,
		UniqueTracks:    header.UniqueTracks,
		UnresolvedPlays: header.UnresolvedPlays,
	}
	if header.FirstPlayUnix.Valid {
		r.FirstPlay = new(time.UnixMilli(header.FirstPlayUnix.Int64).UTC())
	}
	for _, month := range months {
		r.MonthlyPlays[month.Month-1] = month.Plays
		if month.DurationMs.Valid && month.DurationKnownPlays.Valid {
			if r.MonthlyDurationMS == nil {
				r.MonthlyDurationMS = new([12]int64)
				r.MonthlyDurationKnownPlays = new([12]int64)
			}
			r.MonthlyDurationMS[month.Month-1] = month.DurationMs.Int64
			r.MonthlyDurationKnownPlays[month.Month-1] = month.DurationKnownPlays.Int64
		}
	}
	for _, row := range rankings {
		entry := ranking{Name: row.Name, Plays: row.Plays, Rank: row.Rank, CoverDigest: hex.EncodeToString(row.CoverBlobID)}
		if (row.Kind == "track" || row.Kind == "album") && row.DurationMs.Valid && row.DurationKnownPlays.Valid {
			entry.DurationMS = new(row.DurationMs.Int64)
			entry.DurationKnownPlays = new(row.DurationKnownPlays.Int64)
		}
		if row.ArtistName.Valid && row.Kind != "artist" {
			entry.ArtistName = new(row.ArtistName.String)
		}
		switch row.Kind {
		case "track":
			r.TopTracks = append(r.TopTracks, entry)
		case "artist":
			r.TopArtists = append(r.TopArtists, entry)
		case "album":
			r.TopAlbums = append(r.TopAlbums, entry)
		case "genre":
			r.TopGenres = append(r.TopGenres, entry)
		}
	}
	return snapshot{
		SchemaVersion: header.SchemaVersion,
		ListenerUUID:  key.ListenerUUID,
		Year:          header.Year,
		GeneratedAt:   time.UnixMilli(header.GeneratedAtUnix).UTC(),
		Report:        r,
	}, nil
}
