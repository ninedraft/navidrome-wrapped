package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lifecycle"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
)

const refreshQueue = "refresh"

type refreshJob struct {
	Username string `json:"username"`
	Year     int    `json:"year"`
}

type wrappedPlugin struct{}

func init() {
	plugin := wrappedPlugin{}
	lifecycle.Register(plugin)
	scheduler.Register(plugin)
	taskworker.Register(plugin)
}

func main() {}

func (wrappedPlugin) OnInit() error {
	if err := host.TaskCreateQueue(refreshQueue, host.QueueConfig{Concurrency: 1}); err != nil {
		return fmt.Errorf("create Wrapped refresh queue: %w", err)
	}
	if _, err := host.SchedulerScheduleRecurring("0 4 * * *", "", "nightly"); err != nil {
		return fmt.Errorf("schedule nightly Wrapped refresh: %w", err)
	}
	if _, err := host.SchedulerScheduleOneTime(1, "", onLoadScheduleID); err != nil {
		return fmt.Errorf("schedule Wrapped refresh on load: %w", err)
	}
	return nil
}

func (wrappedPlugin) OnCallback(request scheduler.SchedulerCallbackRequest) error {
	year, err := selectReportYear(pdk.GetConfig, request.ScheduleID, time.Now())
	if err != nil {
		return fmt.Errorf("select Wrapped report year: %w", err)
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("Wrapped refresh requested for %d (%s)", year, request.ScheduleID))
	users, err := host.UsersGetUsers()
	if err != nil {
		return fmt.Errorf("list users assigned to Wrapped: %w", err)
	}
	var enqueueErrors []error
	for _, user := range users {
		payload, err := json.Marshal(refreshJob{Username: user.UserName, Year: year})
		if err == nil {
			_, err = host.TaskEnqueue(refreshQueue, payload)
		}
		if err != nil {
			enqueueErrors = append(enqueueErrors, fmt.Errorf("enqueue Wrapped refresh for %q (%d): %w", user.UserName, year, err))
		}
	}
	return errors.Join(enqueueErrors...)
}

func (wrappedPlugin) OnTaskExecute(request taskworker.TaskExecuteRequest) (string, error) {
	var job refreshJob
	if err := json.Unmarshal(request.Payload, &job); err != nil || job.Username == "" || job.Year < 1 {
		return "", errors.New("invalid Wrapped refresh job")
	}
	users, err := host.UsersGetUsers()
	if err != nil {
		return "", fmt.Errorf("list users assigned to Wrapped: %w", err)
	}
	if !slices.ContainsFunc(users, func(user host.User) bool { return user.UserName == job.Username }) {
		return "skipped: listener no longer assigned", nil
	}

	started := time.Now()
	settings, err := resolveRefresh(pdk.GetConfig, job.Year, started)
	if err != nil {
		return "", fmt.Errorf("resolve Wrapped refresh settings: %w", err)
	}
	if err := refreshListener(settings, job.Username, started); err != nil {
		return "", fmt.Errorf("refresh Wrapped report for %q (%d): %w", job.Username, job.Year, err)
	}
	return "", nil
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
	report, err := aggregateReport(settings, scrobbles, tracks)
	if err != nil {
		return fmt.Errorf("aggregate report: %w", err)
	}
	if err := uploadSnapshot(host.HTTPSend, host.SubsonicAPICallRaw, settings, username, started, report); err != nil {
		return fmt.Errorf("upload snapshot: %w", err)
	}
	pdk.Log(pdk.LogDebug, fmt.Sprintf("Uploaded %d plays across %d distinct media files for %q", report.TotalPlays, report.UniqueTracks, username))
	return nil
}
