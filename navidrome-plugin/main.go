package main

import (
	"fmt"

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
	if _, err := host.SchedulerScheduleOneTime(1, "", "on-load"); err != nil {
		return fmt.Errorf("schedule Wrapped refresh on load: %w", err)
	}
	return nil
}

func (wrappedPlugin) OnCallback(request scheduler.SchedulerCallbackRequest) error {
	pdk.Log(pdk.LogInfo, "Wrapped refresh requested ("+request.ScheduleID+")")
	return nil
}
