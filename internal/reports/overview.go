package reports

import (
	_ "embed"
	"html/template"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/reportwindow"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

//go:embed overview.html
var overviewHTML string

var overview = template.Must(template.New("overview").Funcs(template.FuncMap{
	"activity":     overviewActivityFor,
	"rankDuration": overviewRankDuration,
	"number":       overviewNumber,
	"percent":      overviewPercent,
	"topRanks":     overviewTopRanks,
}).Parse(overviewHTML))

type overviewPage struct {
	snapshot
	Years      []db.ListReportYearsRow
	SignOut    bool
	Period     overviewPeriod
	DemoCovers map[string]template.URL
}

type overviewPeriod struct {
	Generated time.Time
	Start     time.Time
	End       time.Time
	Available bool
}

func overviewPeriodFor(data snapshot) overviewPeriod {
	loc, err := time.LoadLocation(data.Report.Timezone)
	if err != nil {
		return overviewPeriod{Generated: data.GeneratedAt}
	}
	start, end := reportwindow.Bounds(int(data.Year), loc, data.GeneratedAt)
	return overviewPeriod{Generated: data.GeneratedAt.In(loc), Start: start, End: end.In(loc), Available: true}
}

type overviewRank struct {
	ranking
	Place int
}

// overviewRankDuration describes estimates and their coverage without treating
// legacy or missing metadata as a zero-length recording.
func overviewRankDuration(entry overviewRank) string {
	return overviewDurationLabel(entry.Plays, entry.DurationMS, entry.DurationKnownPlays)
}

func overviewDurationLabel(plays int64, duration, known *int64) string {
	if duration == nil || known == nil || (*known == 0 && plays > 0) {
		return "Duration unavailable"
	}
	label := "Estimated " + overviewDuration(*duration)
	if *known < plays {
		label += " (" + overviewNumber(*known) + " of " + overviewNumber(plays) + " plays)"
	}
	return label
}

// Round to the nearest second, with half seconds rounded up. Hours do not wrap.
func overviewDuration(ms int64) string {
	seconds := ms / 1000
	if ms%1000 >= 500 {
		seconds++
	}
	hours, minutes, seconds := seconds/3600, seconds%3600/60, seconds%60
	if hours > 0 {
		label := strconv.FormatInt(hours, 10) + "h"
		if minutes > 0 {
			label += " " + strconv.FormatInt(minutes, 10) + "m"
		}
		if seconds > 0 {
			label += " " + strconv.FormatInt(seconds, 10) + "s"
		}
		return label
	}
	if minutes > 0 {
		return strconv.FormatInt(minutes, 10) + "m " + strconv.FormatInt(seconds, 10) + "s"
	}
	return strconv.FormatInt(seconds, 10) + "s"
}

func overviewTopRanks(ranks []ranking) []overviewRank {
	ranks = ranks[:min(len(ranks), 10)]
	entries := make([]overviewRank, 0, len(ranks))
	place := 0
	for i, entry := range ranks {
		if i == 0 || entry.Plays != ranks[i-1].Plays {
			place = i + 1
		}
		entries = append(entries, overviewRank{ranking: entry, Place: place})
	}
	return entries
}

type overviewMonth struct {
	Name     string
	Short    string
	Plays    int64
	Percent  float64
	Peak     bool
	Duration string
}

type overviewActivity struct {
	Months    []overviewMonth
	Peak      overviewMonth
	PeakCount int
}

func overviewActivityFor(report report) overviewActivity {
	// The report closes at the start of December.
	months := report.MonthlyPlays[:time.December-1]
	peak := slices.Max(months)
	result := overviewActivity{Months: make([]overviewMonth, 0, len(months))}
	for i, plays := range months {
		name := time.Month(i + 1).String()
		month := overviewMonth{
			Name:    name,
			Short:   name[:3],
			Plays:   plays,
			Percent: overviewPercent(plays, peak),
			Peak:    plays > 0 && plays == peak,
		}
		if report.MonthlyDurationMS != nil && report.MonthlyDurationKnownPlays != nil {
			month.Duration = overviewDurationLabel(plays, &report.MonthlyDurationMS[i], &report.MonthlyDurationKnownPlays[i])
		} else {
			month.Duration = "Duration unavailable"
		}
		if month.Peak {
			if result.PeakCount == 0 {
				result.Peak = month
			}
			result.PeakCount++
		}
		result.Months = append(result.Months, month)
	}
	return result
}

func overviewPercent(value, maxValue int64) float64 {
	if maxValue == 0 {
		return 0
	}
	return 100 * float64(value) / float64(maxValue)
}

func overviewNumber(value int64) string {
	digits := strconv.FormatInt(value, 10)
	var result strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			result.WriteByte(',')
		}
		result.WriteRune(digit)
	}
	return result.String()
}
