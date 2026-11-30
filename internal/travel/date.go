package travel

import "time"

// Period returns the first and last day covered by a date written as "YYYY",
// "YYYY-MM" or "YYYY-MM-DD".
func Period(s string) (first, last time.Time, ok bool) {
	for _, f := range []struct {
		layout       string
		years, month int
		days         int
	}{
		{"2006-01-02", 0, 0, 1},
		{"2006-01", 0, 1, 0},
		{"2006", 1, 0, 0},
	} {
		if len(s) != len(f.layout) {
			continue
		}
		t, err := time.Parse(f.layout, s)
		if err != nil || t.Year() < 1900 || t.Year() > 2200 {
			break
		}
		return t, t.AddDate(f.years, f.month, f.days).AddDate(0, 0, -1), true
	}
	return time.Time{}, time.Time{}, false
}

// Upcoming reports whether a trip starting on start has not begun by today.
func Upcoming(start string, today time.Time) bool {
	first, _, ok := Period(start)
	y, m, d := today.Date()
	return ok && first.After(time.Date(y, m, d, 0, 0, 0, 0, time.UTC))
}
