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
	"months":    overviewMonths,
	"number":    overviewNumber,
	"percent":   overviewPercent,
	"rankPages": func(ranks []ranking) [][]ranking { return slices.Collect(slices.Chunk(ranks, 5)) },
}).Parse(overviewHTML))

type overviewMonth struct {
	Name    string
	Short   string
	Plays   int64
	Percent float64
	Peak    bool
}

func overviewMonths(counts [12]int64) []overviewMonth {
	// The report closes at the start of December.
	months := counts[:time.December-1]
	peak := slices.Max(months)
	result := make([]overviewMonth, 0, len(months))
	for i, plays := range months {
		name := time.Month(i + 1).String()
		result = append(result, overviewMonth{
			Name:    name,
			Short:   name[:3],
			Plays:   plays,
			Percent: overviewPercent(plays, peak),
			Peak:    plays > 0 && plays == peak,
		})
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
