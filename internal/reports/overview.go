package reports

import (
	_ "embed"
	"html/template"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed overview.html
var overviewHTML string

var overview = template.Must(template.New("overview").Funcs(template.FuncMap{
	"activity":  overviewActivityFor,
	"number":    overviewNumber,
	"percent":   overviewPercent,
	"rankPages": overviewRankPages,
}).Parse(overviewHTML))

type overviewRank struct {
	ranking
	Place int
}

func overviewRankPages(ranks []ranking) [][]overviewRank {
	entries := make([]overviewRank, 0, len(ranks))
	place := 0
	for i, entry := range ranks {
		if i == 0 || entry.Plays != ranks[i-1].Plays {
			place = i + 1
		}
		entries = append(entries, overviewRank{ranking: entry, Place: place})
	}
	return slices.Collect(slices.Chunk(entries, 10))
}

type overviewMonth struct {
	Name    string
	Short   string
	Plays   int64
	Percent float64
	Peak    bool
}

type overviewActivity struct {
	Months    []overviewMonth
	Peak      overviewMonth
	PeakCount int
}

func overviewActivityFor(counts [12]int64) overviewActivity {
	// The report closes at the start of December.
	months := counts[:time.December-1]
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
