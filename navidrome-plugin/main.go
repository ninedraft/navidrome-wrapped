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
		return errors.New("create Wrapped refresh queue failed")
	}
	if _, err := host.SchedulerScheduleRecurring("0 4 * * *", "", "nightly"); err != nil {
		return errors.New("schedule nightly Wrapped refresh failed")
	}
	if _, err := host.SchedulerScheduleOneTime(1, "", onLoadScheduleID); err != nil {
		return errors.New("schedule Wrapped refresh on load failed")
	}
	return nil
}

func (wrappedPlugin) OnCallback(request scheduler.SchedulerCallbackRequest) error {
	started := time.Now()
	year, err := selectReportYear(pdk.GetConfig, request.ScheduleID, started)
	if err != nil {
		return fmt.Errorf("select Wrapped report year: %w", err)
	}
	users, err := host.UsersGetUsers()
	if err != nil {
		return errors.New("list users assigned to Wrapped failed")
	}
	failed := 0
	for _, user := range users {
		payload, err := json.Marshal(refreshJob{Username: user.UserName, Year: year})
		if err == nil {
			_, err = host.TaskEnqueue(refreshQueue, payload)
		}
		if err != nil {
			failed++
		}
	}
	trigger := "other"
	switch request.ScheduleID {
	case onLoadScheduleID, "nightly":
		trigger = request.ScheduleID
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("Wrapped refresh queued trigger=%s year=%d assigned=%d queued=%d failed=%d duration_ms=%d",
		trigger, year, len(users), len(users)-failed, failed, time.Since(started).Milliseconds()))
	if failed > 0 {
		return fmt.Errorf("enqueue Wrapped refresh failed for %d of %d assigned listeners", failed, len(users))
	}
	return nil
}

func (wrappedPlugin) OnTaskExecute(request taskworker.TaskExecuteRequest) (string, error) {
	var job refreshJob
	if err := json.Unmarshal(request.Payload, &job); err != nil || job.Username == "" || job.Year < 1 {
		return "", errors.New("invalid Wrapped refresh job")
	}
	users, err := host.UsersGetUsers()
	if err != nil {
		return "", errors.New("list users assigned to Wrapped failed")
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
		return "", fmt.Errorf("refresh Wrapped report for %d: %w", job.Year, err)
	}
	return "", nil
}

func refreshListener(settings refreshSettings, username string, started time.Time) (err error) {
	// Only return fixed messages or sanitized upload errors from this function.
	defer func() {
		duration := time.Since(started).Milliseconds()
		if err != nil {
			pdk.Log(pdk.LogWarn, fmt.Sprintf("Wrapped refresh failed year=%d duration_ms=%d: %s", settings.Year, duration, err))
			return
		}
		pdk.Log(pdk.LogDebug, fmt.Sprintf("Wrapped refresh upload accepted year=%d duration_ms=%d", settings.Year, duration))
	}()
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
		return errors.New("aggregate report failed")
	}
	if err := uploadSnapshot(host.HTTPSend, host.SubsonicAPICallRaw, settings, username, started, report); err != nil {
		return fmt.Errorf("upload snapshot: %w", err)
	}
	return nil
}
