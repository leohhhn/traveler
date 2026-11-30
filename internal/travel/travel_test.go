package travel

import (
	"testing"
	"time"
)

var today = time.Date(2026, 6, 15, 23, 0, 0, 0, time.Local)

func TestPeriod(t *testing.T) {
	for _, c := range []struct{ in, first, last string }{
		{"2024", "2024-01-01", "2024-12-31"},
		{"2024-02", "2024-02-01", "2024-02-29"},
		{"2024-05-17", "2024-05-17", "2024-05-17"},
	} {
		first, last, ok := Period(c.in)
		if !ok || first.Format("2006-01-02") != c.first || last.Format("2006-01-02") != c.last {
			t.Errorf("Period(%q) = %v %v %v", c.in, first, last, ok)
		}
	}
	for _, bad := range []string{"", "24", "2024-13", "2023-02-29", "2024-5-1", "0001", "2024-05-17T00:00", "yyyy"} {
		if _, _, ok := Period(bad); ok {
			t.Errorf("Period(%q) accepted", bad)
		}
	}
}

func TestUpcoming(t *testing.T) {
	for start, want := range map[string]bool{
		"2025": false, "2026": false, "2026-06": false, "2026-06-15": false,
		"2026-06-16": true, "2026-07": true, "2027": true,
	} {
		if got := Upcoming(start, today); got != want {
			t.Errorf("Upcoming(%q) = %v", start, got)
		}
	}
}

func TestValidateTrip(t *testing.T) {
	for _, c := range []struct {
		start, end string
		ok         bool
	}{
		{"2024", "", true},
		{"2024-05", "2024", true},
		{"2024-05-17", "2024-05-17", true},
		{"2024-05-17", "2024-05-16", false},
		{"2024", "2023", false},
		{"", "2024", false},
		{"2024", "soon", false},
	} {
		trip := Trip{Title: "x", StartDate: c.start, EndDate: c.end}
		if err := trip.Validate(1); (err == nil) != c.ok {
			t.Errorf("%s..%s: %v", c.start, c.end, err)
		}
	}
	if err := (&Trip{Title: "  ", StartDate: "2024"}).Validate(1); err == nil {
		t.Error("blank title accepted")
	}
	if err := (&Trip{Title: "x", StartDate: "2024"}).Validate(0); err == nil {
		t.Error("trip without places accepted")
	}
}

func TestCalculate(t *testing.T) {
	city := func(id int64, code string, visited, wish bool) Place {
		return Place{ID: id, Kind: KindCity, CountryCode: code, MarkedVisited: visited, Wishlist: wish}
	}
	got := Calculate(Snapshot{
		Places: []Place{
			city(1, "JP", false, false), // past trip
			city(2, "FR", false, false), // upcoming trip
			city(3, "IT", false, true),  // wishlist only
			city(4, "ES", true, true),   // visited, want to return
			{ID: 5, Kind: KindCountry, CountryCode: "FR", Wishlist: true},
			city(6, "JP", false, false), // upcoming, in a visited country
		},
		Trips: []Trip{
			{StartDate: "2020", PlaceIDs: []int64{1}},
			{StartDate: "2030", PlaceIDs: []int64{1, 2, 6}},
		},
	}, today)

	places := map[int64]string{1: "visited", 2: "planned", 3: "wishlist", 4: "visited", 5: "wishlist", 6: "planned"}
	for id, want := range places {
		if class := got.ByPlace[id].Class(); class != want {
			t.Errorf("place %d = %q, want %q", id, class, want)
		}
	}
	// A city wishlist does not colour its country.
	countries := map[string]string{"JP": "visited", "FR": "planned", "IT": "", "ES": "visited"}
	for code, want := range countries {
		if class := got.Countries[code].Class(); class != want {
			t.Errorf("country %s = %q, want %q", code, class, want)
		}
	}
	if got.Countries["JP"].Planned {
		t.Error("a visited country is also marked planned")
	}
}
