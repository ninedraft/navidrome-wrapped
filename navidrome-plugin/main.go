package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lifecycle"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
)

type wrappedPlugin struct{}

func init() {
	plugin := wrappedPlugin{}
	lifecycle.Register(plugin)
	scheduler.Register(plugin)
}

func main() {}

func (wrappedPlugin) OnInit() error {
	if _, err := host.SchedulerScheduleRecurring("0 4 * * *", "", "nightly"); err != nil {
		return fmt.Errorf("schedule nightly Wrapped refresh: %w", err)
	}
	if _, err := host.SchedulerScheduleOneTime(1, "", onLoadScheduleID); err != nil {
		return fmt.Errorf("schedule Wrapped refresh on load: %w", err)
	}
	return nil
}

func (wrappedPlugin) OnCallback(request scheduler.SchedulerCallbackRequest) error {
	started := time.Now()
	settings, err := resolveRefresh(pdk.GetConfig, request.ScheduleID, started)
	if err != nil {
		return fmt.Errorf("resolve Wrapped refresh settings: %w", err)
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("Wrapped refresh requested for %d (%s)", settings.Year, request.ScheduleID))
	users, err := host.UsersGetUsers()
	if err != nil {
		return fmt.Errorf("list users assigned to Wrapped: %w", err)
	}
	for _, user := range users {
		if err := refreshListener(settings, user.UserName, started); err != nil {
			pdk.Log(pdk.LogWarn, fmt.Sprintf("Wrapped refresh for %q (%d): %v", user.UserName, settings.Year, err))
		}
	}
	return nil
}

func refreshListener(settings refreshSettings, username string, started time.Time) error {
	// Host error details can contain credentials.
	scrobbles, err := fetchScrobbles(host.ScrobbleRetrieverGetScrobbles, username, settings.StartUnix, settings.EndUnix)
	if err != nil {
		return errors.New("fetch scrobbles failed")
	}
	tracks, err := resolveTracks(host.MatcherMatchSongs, username, scrobbles)
	if err != nil {
		return errors.New("match scrobbled tracks failed")
	}
	report := aggregateReport(settings, scrobbles, tracks)
	if err := uploadSnapshot(host.HTTPSend, host.SubsonicAPICallRaw, settings, username, started, report); err != nil {
		return fmt.Errorf("upload snapshot: %w", err)
	}
	pdk.Log(pdk.LogDebug, fmt.Sprintf("Uploaded %d plays across %d distinct media files for %q", report.TotalPlays, report.UniqueTracks, username))
	return nil
}
