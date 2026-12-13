package main

import (
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

type WrappedPlugin = wrappedPlugin

const Synology = synology

var ResolveRefresh = resolveRefresh
var SelectReportYear = selectReportYear
var FetchScrobbles = fetchScrobbles
var ResolveTracks = resolveTracks
var AggregateReportWithError = aggregateReport

func AggregateReport(settings refreshSettings, scrobbles []host.ScrobbleRef, resolved map[string]*types.Track) reportBody {
	report, err := aggregateReport(settings, scrobbles, resolved)
	if err != nil {
		panic(err)
	}
	return report
}

var UploadSnapshot = uploadSnapshot
