package reportwindow

import "time"

// Bounds returns the inclusive start and exclusive end of the report window.
func Bounds(year int, loc *time.Location, collectionStart time.Time) (start, end time.Time) {
	start = time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
	end = time.Date(year, time.December, 1, 0, 0, 0, 0, loc)
	if rounded := collectionStart.Truncate(time.Second); rounded.Before(end) {
		end = rounded
	}
	return start, end
}
