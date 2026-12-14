package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
)

const (
	coverFieldOverhead = len(`,"cover_base64":""`)
	// Navidrome v0.65.0 returns the stock placeholder unchanged when a size is requested.
	placeholderDigest = "273a4dbd61dfbb0a12d5d8ffe780eb7a3d4d000bc9771c5411cc70ae4dfa8a1f"
)

type snapshotUpload struct {
	Username      string     `json:"navidrome_username"`
	SchemaVersion int        `json:"schema_version"`
	Year          int        `json:"year"`
	GeneratedAt   time.Time  `json:"generated_at"`
	Report        reportBody `json:"report"`
}

func uploadSnapshot(send func(host.HTTPRequest) (*host.HTTPResponse, error), getCover func(string) (string, []byte, error), settings refreshSettings, username string, started time.Time, report reportBody) error {
	body, err := encodeSnapshot(getCover, settings, username, started, report)
	if err != nil {
		return err
	}
	request := host.HTTPRequest{
		Method:            http.MethodPost,
		URL:               settings.IngestURL,
		Body:              body,
		NoFollowRedirects: true,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + settings.IngestToken,
		},
	}
	response, err := send(request)
	if err != nil || (response.StatusCode >= 500 && response.StatusCode < 600) {
		response, err = send(request)
	}
	if err != nil {
		// Host errors may include request details.
		return errors.New("HTTP transport failed on retry")
	}
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("ingest returned HTTP %d", response.StatusCode)
	}
	return nil
}

func encodeSnapshot(getCover func(string) (string, []byte, error), settings refreshSettings, username string, started time.Time, report reportBody) ([]byte, error) {
	snapshot := snapshotUpload{
		Username:      username,
		SchemaVersion: 1,
		Year:          settings.Year,
		GeneratedAt:   started.UTC().Truncate(time.Millisecond),
		Report:        report,
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	if len(body) > protocol.MaxUploadBytes {
		return nil, errors.New("snapshot without covers exceeds 8 MiB")
	}

	remaining := protocol.MaxUploadBytes - len(body)
	addCovers := func(entries []ranking, prefix string) []ranking {
		entries = slices.Clone(entries)
		for i := range entries {
			if remaining < coverFieldOverhead+base64.StdEncoding.EncodedLen(1) {
				break
			}
			query := url.Values{"id": {prefix + entries[i].id}, "size": {"512"}, "u": {username}}
			contentType, raw, err := getCover("getCoverArt?" + query.Encode())
			if err != nil || len(raw) == 0 || len(raw) >= protocol.MaxCoverBytes || !strings.HasPrefix(contentType, "image/") {
				continue
			}
			cost := coverFieldOverhead + base64.StdEncoding.EncodedLen(len(raw))
			if cost > remaining || (contentType == "image/webp" && fmt.Sprintf("%x", sha256.Sum256(raw)) == placeholderDigest) {
				continue
			}
			entries[i].CoverBase64 = base64.StdEncoding.EncodeToString(raw)
			remaining -= cost
		}
		return entries
	}
	snapshot.Report.TopTracks = addCovers(report.TopTracks, "mf-")
	snapshot.Report.TopAlbums = addCovers(report.TopAlbums, "al-")
	if remaining < protocol.MaxUploadBytes-len(body) {
		withCovers, err := json.Marshal(snapshot)
		if err != nil {
			return nil, fmt.Errorf("encode snapshot with covers: %w", err)
		}
		if len(withCovers) <= protocol.MaxUploadBytes {
			body = withCovers
		}
	}

	return body, nil
}
