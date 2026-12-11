package main

import (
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
	settings, err := resolveRefresh(pdk.GetConfig, request.ScheduleID, time.Now())
	if err != nil {
		return fmt.Errorf("resolve Wrapped refresh settings: %w", err)
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("Wrapped refresh requested for %d (%s)", settings.Year, request.ScheduleID))
	users, err := host.UsersGetUsers()
	if err != nil {
		return fmt.Errorf("list users assigned to Wrapped: %w", err)
	}
	for _, user := range users {
		scrobbles, err := fetchScrobbles(host.ScrobbleRetrieverGetScrobbles, user.UserName, settings.StartUnix, settings.EndUnix)
		if err != nil {
			pdk.Log(pdk.LogWarn, err.Error())
			continue
		}
		tracks, err := resolveTracks(host.MatcherMatchSongs, user.UserName, scrobbles)
		if err != nil {
			pdk.Log(pdk.LogWarn, err.Error())
			continue
		}
		report := aggregateReport(settings, scrobbles, tracks)
		pdk.Log(pdk.LogDebug, fmt.Sprintf("Collected %d plays across %d distinct media files for %q", report.TotalPlays, report.UniqueTracks, user.UserName))
	}
	return nil
}
