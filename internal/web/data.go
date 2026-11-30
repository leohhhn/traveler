package web

import (
	"context"
	"strconv"
	"strings"

	"github.com/leohhhn/traveler/internal/store"
	"github.com/leohhhn/traveler/internal/travel"
)

// model is the user's data together with the calculated statuses.
type model struct {
	travel.Snapshot
	travel.Statuses
	byID  map[int64]travel.Place
	byRef map[string]travel.Place
}

func (s *server) load(ctx context.Context) (*model, error) {
	snap, err := s.Store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	travel.SortTrips(snap.Trips)
	m := &model{Snapshot: snap, Statuses: travel.Calculate(snap, s.Now()),
		byID: map[int64]travel.Place{}, byRef: map[string]travel.Place{}}
	for _, p := range snap.Places {
		m.byID[p.ID] = p
		m.byRef[p.Ref()] = p
	}
	return m, nil
}

func (m *model) trip(id int64) (travel.Trip, bool) {
	for _, t := range m.Trips {
		if t.ID == id {
			return t, true
		}
	}
	return travel.Trip{}, false
}

func (s *server) countryName(code string) string {
	if c, ok := s.Geo.Country(code); ok {
		return c.Name
	}
	return code
}

// resolve turns a reference into a place, which may not be stored yet.
func (s *server) resolve(m *model, ref string) (travel.Place, error) {
	if p, ok := m.byRef[ref]; ok {
		// Countries and dataset cities are matched again by their natural key,
		// so they can be recreated if removed in the meantime.
		if p.Kind == travel.KindCountry || p.GeonamesID != 0 {
			p.ID = 0
		}
		return p, nil
	}
	kind, value, _ := strings.Cut(ref, ":")
	switch kind {
	case "place":
		// A hand-added town that is not stored. If the ref is from before an
		// import, say so: its number may now belong to another town.
		number, generation, _ := strings.Cut(value, "~")
		if _, err := strconv.ParseInt(number, 10, 64); err == nil && generation != m.Generation {
			return travel.Place{}, store.ErrStale
		}
	case "country":
		if c, ok := s.Geo.Country(value); ok {
			return travel.Place{Kind: travel.KindCountry, CountryCode: c.Code, Name: c.Name, Lat: c.Lat, Lng: c.Lng}, nil
		}
	case "city":
		if id, err := strconv.ParseInt(value, 10, 64); err == nil {
			if c, ok := s.Geo.City(id); ok {
				return travel.Place{Kind: travel.KindCity, CountryCode: c.CountryCode, GeonamesID: c.ID,
					Name: c.Name, Lat: c.Lat, Lng: c.Lng}, nil
			}
		}
	}
	return travel.Place{}, travel.Invalidf("unknown place %q", ref)
}
