package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
)

type snapshotUpload struct {
	Username      string     `json:"navidrome_username"`
	SchemaVersion int        `json:"schema_version"`
	Year          int        `json:"year"`
	GeneratedAt   time.Time  `json:"generated_at"`
	Report        reportBody `json:"report"`
}

func uploadSnapshot(send func(host.HTTPRequest) (*host.HTTPResponse, error), settings refreshSettings, username string, started time.Time, report reportBody) error {
	body, err := json.Marshal(snapshotUpload{
		Username:      username,
		SchemaVersion: 1,
		Year:          settings.Year,
		GeneratedAt:   started.UTC().Truncate(time.Millisecond),
		Report:        report,
	})
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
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
