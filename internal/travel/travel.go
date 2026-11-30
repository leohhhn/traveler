// Package travel holds the domain model: places, trips and the rules that
// decide what counts as visited.
package travel

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Kind is the type of a place.
type Kind string

const (
	KindCountry Kind = "country"
	KindCity    Kind = "city"
)

// Place is a country or city the user cares about.
type Place struct {
	ID            int64   `json:"id"`
	Kind          Kind    `json:"kind"`
	CountryCode   string  `json:"country_code"`
	GeonamesID    int64   `json:"geonames_id,omitempty"` // 0 for countries and hand-added towns
	Name          string  `json:"name"`
	Lat           float64 `json:"lat"`
	Lng           float64 `json:"lng"`
	MarkedVisited bool    `json:"marked_visited"`
	Wishlist      bool    `json:"wishlist"`
	CreatedAt     string  `json:"created_at"`
	UpdatedAt     string  `json:"updated_at"`
	// Generation is the Snapshot.Generation the ID belongs to. It is not exported.
	Generation string `json:"-"`
}

// Ref is the identifier used in URLs and requests: "country:JP",
// "city:1850147" or, for hand-added towns, "place:12". After an import the last
// form carries the generation, as in "place:12~K3QJ", because imports reuse ids.
func (p Place) Ref() string {
	switch {
	case p.Kind == KindCountry:
		return "country:" + p.CountryCode
	case p.GeonamesID != 0:
		return "city:" + strconv.FormatInt(p.GeonamesID, 10)
	}
	ref := "place:" + strconv.FormatInt(p.ID, 10)
	if p.Generation != "" {
		ref += "~" + p.Generation
	}
	return ref
}

// Trip is a period of time and the places visited during it.
type Trip struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	StartDate   string  `json:"start_date"`
	EndDate     string  `json:"end_date,omitempty"`
	Description string  `json:"description,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	PlaceIDs    []int64 `json:"place_ids"` // in trip order
	// Revision changes every time the stored trip does. A change to a trip must
	// name the revision it was based on. It is not exported.
	Revision string `json:"-"`
}

// Dates is the trip's period for display.
func (t Trip) Dates() string {
	if t.EndDate == "" || t.EndDate == t.StartDate {
		return t.StartDate
	}
	return t.StartDate + " to " + t.EndDate
}

// ErrInvalid marks errors caused by bad input; their text is safe to show.
var ErrInvalid = errors.New("invalid input")

// Invalidf builds an error that wraps ErrInvalid.
func Invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

const (
	maxTitle       = 200
	maxDescription = 10_000
	maxName        = 120
	maxTripPlaces  = 500
)

// Validate trims the trip's text fields and checks them.
func (t *Trip) Validate(placeCount int) error {
	t.Title = strings.TrimSpace(t.Title)
	t.StartDate = strings.TrimSpace(t.StartDate)
	t.EndDate = strings.TrimSpace(t.EndDate)
	t.Description = strings.TrimSpace(t.Description)
	switch {
	case t.Title == "":
		return Invalidf("a trip needs a title")
	case utf8.RuneCountInString(t.Title) > maxTitle:
		return Invalidf("the title is longer than %d characters", maxTitle)
	case utf8.RuneCountInString(t.Description) > maxDescription:
		return Invalidf("the description is longer than %d characters", maxDescription)
	case placeCount == 0:
		return Invalidf("a trip needs at least one place")
	case placeCount > maxTripPlaces:
		return Invalidf("a trip can hold at most %d places", maxTripPlaces)
	}
	first, _, ok := Period(t.StartDate)
	if !ok {
		return Invalidf("the start date must be YYYY, YYYY-MM or YYYY-MM-DD")
	}
	if t.EndDate != "" {
		_, last, ok := Period(t.EndDate)
		if !ok {
			return Invalidf("the end date must be YYYY, YYYY-MM or YYYY-MM-DD")
		}
		if last.Before(first) {
			return Invalidf("the trip ends before it starts")
		}
	}
	return nil
}

// ValidateName trims and checks the name of a hand-added town.
func ValidateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return "", Invalidf("a name of 1 to %d characters is required", maxName)
	}
	return name, nil
}

// ValidCoordinates reports whether lat and lng are on the globe.
func ValidCoordinates(lat, lng float64) bool {
	return lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180
}

// Status says how a place relates to the user. It is calculated, never stored.
type Status struct {
	Visited  bool // marked by hand, in a started trip, or (countries) has a visited city
	Planned  bool // in an upcoming trip and not yet visited
	Wishlist bool
}

// Class is the single status used for colouring.
func (s Status) Class() string {
	switch {
	case s.Visited:
		return "visited"
	case s.Planned:
		return "planned"
	case s.Wishlist:
		return "wishlist"
	}
	return ""
}

// Snapshot is all of the user's data.
type Snapshot struct {
	Places []Place `json:"places"`
	Trips  []Trip  `json:"trips"`
	// Generation changes on every import. It is not exported.
	Generation string `json:"-"`
}

// Statuses is the calculated view of a snapshot.
type Statuses struct {
	ByPlace   map[int64]Status  // by place id
	Countries map[string]Status // by country code, including cities' effect
}

// Calculate applies the visited rules as of today.
func Calculate(s Snapshot, today time.Time) Statuses {
	started, upcoming := map[int64]bool{}, map[int64]bool{}
	for _, t := range s.Trips {
		target := started
		if Upcoming(t.StartDate, today) {
			target = upcoming
		}
		for _, id := range t.PlaceIDs {
			target[id] = true
		}
	}

	out := Statuses{ByPlace: map[int64]Status{}, Countries: map[string]Status{}}
	for _, p := range s.Places {
		st := Status{Visited: p.MarkedVisited || started[p.ID], Wishlist: p.Wishlist}
		st.Planned = !st.Visited && upcoming[p.ID]
		out.ByPlace[p.ID] = st

		c := out.Countries[p.CountryCode]
		c.Visited = c.Visited || st.Visited
		// A trip to a city also plans its country; a city wishlist does not.
		c.Planned = c.Planned || st.Planned
		if p.Kind == KindCountry {
			c.Wishlist = p.Wishlist
		}
		out.Countries[p.CountryCode] = c
	}
	for code, c := range out.Countries {
		c.Planned = c.Planned && !c.Visited
		out.Countries[code] = c
	}
	return out
}

// SortTrips orders trips by start date, newest first.
func SortTrips(trips []Trip) {
	sort.SliceStable(trips, func(i, j int) bool {
		if trips[i].StartDate != trips[j].StartDate {
			return trips[i].StartDate > trips[j].StartDate
		}
		return trips[i].ID > trips[j].ID
	})
}
