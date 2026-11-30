package web

import (
	"net/http"
	"slices"
	"sort"
	"strconv"

	"github.com/leohhhn/traveler/internal/store"
	"github.com/leohhhn/traveler/internal/travel"
)

// placeView is a place as shown in lists and forms.
type placeView struct {
	Ref, Name, Country, CountryCode string
	IsCountry                       bool
	Class                           string
}

type tripView struct {
	travel.Trip
	Upcoming bool
	Places   []placeView
}

func (s *server) placeView(m *model, p travel.Place) placeView {
	v := placeView{Ref: p.Ref(), Name: p.Name, Country: s.countryName(p.CountryCode),
		CountryCode: p.CountryCode, IsCountry: p.Kind == travel.KindCountry}
	if v.IsCountry {
		v.Class = m.Countries[p.CountryCode].Class()
	} else {
		v.Class = m.ByPlace[p.ID].Class()
	}
	return v
}

func (s *server) tripView(m *model, t travel.Trip) tripView {
	v := tripView{Trip: t, Upcoming: travel.Upcoming(t.StartDate, s.Now())}
	for _, id := range t.PlaceIDs {
		v.Places = append(v.Places, s.placeView(m, m.byID[id]))
	}
	return v
}

func (s *server) globePage(w http.ResponseWriter, r *http.Request) error {
	return s.render(w, http.StatusOK, "globe", view{Title: "Globe", Nav: "globe"})
}

type countryGroup struct {
	Code, Name, Class string
	Cities            []placeView
}

type stats struct{ Countries, Cities, Trips, Wishlist int }

func (s *server) placesPage(w http.ResponseWriter, r *http.Request) error {
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	st := stats{Trips: len(m.Trips)}
	groups := map[string]*countryGroup{}
	for code, status := range m.Countries {
		groups[code] = &countryGroup{Code: code, Name: s.countryName(code), Class: status.Class()}
		if status.Visited {
			st.Countries++
		}
	}
	for _, p := range m.Places { // already ordered by name
		status := m.ByPlace[p.ID]
		if status.Wishlist {
			st.Wishlist++
		}
		if p.Kind != travel.KindCity {
			continue
		}
		if status.Visited {
			st.Cities++
		}
		g := groups[p.CountryCode]
		g.Cities = append(g.Cities, s.placeView(m, p))
	}
	list := make([]*countryGroup, 0, len(groups))
	for _, g := range groups {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return s.render(w, http.StatusOK, "places", view{Title: "Places", Nav: "places", Data: struct {
		Stats  stats
		Groups []*countryGroup
	}{st, list}})
}

func (s *server) tripsPage(w http.ResponseWriter, r *http.Request) error {
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	var trips []tripView
	for _, t := range m.Trips {
		trips = append(trips, s.tripView(m, t))
	}
	return s.render(w, http.StatusOK, "trips", view{Title: "Trips", Nav: "trips", Data: trips})
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func (s *server) loadTrip(r *http.Request) (*model, travel.Trip, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, travel.Trip{}, err
	}
	m, err := s.load(r.Context())
	if err != nil {
		return nil, travel.Trip{}, err
	}
	t, ok := m.trip(id)
	if !ok {
		return nil, travel.Trip{}, store.ErrNotFound
	}
	return m, t, nil
}

func (s *server) tripPage(w http.ResponseWriter, r *http.Request) error {
	m, t, err := s.loadTrip(r)
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "trip", view{Title: t.Title, Nav: "trips", Data: s.tripView(m, t)})
}

func (s *server) newTripPage(w http.ResponseWriter, r *http.Request) error {
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	var v tripView
	// ?ref=... preselects places, e.g. from the globe's side panel.
	for _, ref := range r.URL.Query()["ref"] {
		p, err := s.resolve(m, ref)
		if err != nil {
			return err
		}
		pv := s.placeView(m, p)
		pv.Ref = ref
		v.Places = append(v.Places, pv)
	}
	return s.render(w, http.StatusOK, "tripform", view{Title: "New trip", Nav: "trips", Data: v})
}

func (s *server) editTripPage(w http.ResponseWriter, r *http.Request) error {
	m, t, err := s.loadTrip(r)
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "tripform", view{Title: "Edit trip", Nav: "trips", Data: s.tripView(m, t)})
}

type panelView struct {
	placeView
	Lat, Lng      float64
	HasPoint      bool
	Custom        bool
	MarkedVisited bool
	Wishlist      bool
	Status        travel.Status
	Cities        []placeView // for countries
	Trips         []tripView
}

func (s *server) panelFragment(w http.ResponseWriter, r *http.Request) error {
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	ref := r.URL.Query().Get("ref")
	p, err := s.resolve(m, ref)
	if err != nil {
		return err
	}
	stored, ok := m.byRef[ref]
	v := panelView{placeView: s.placeView(m, p), Lat: p.Lat, Lng: p.Lng, HasPoint: true,
		Custom: p.Kind == travel.KindCity && p.GeonamesID == 0}
	if ok {
		v.placeView = s.placeView(m, stored)
		v.MarkedVisited, v.Wishlist = stored.MarkedVisited, stored.Wishlist
		v.Status = m.ByPlace[stored.ID]
	}
	if v.IsCountry {
		c, _ := s.Geo.Country(p.CountryCode)
		v.HasPoint = c.HasPoint
		v.Status = m.Countries[p.CountryCode]
		v.Class = v.Status.Class()
		for _, other := range m.Places {
			if other.Kind == travel.KindCity && other.CountryCode == p.CountryCode {
				v.Cities = append(v.Cities, s.placeView(m, other))
			}
		}
	}
	// A country lists the trips to itself and to any of its cities.
	for _, t := range m.Trips {
		if slices.ContainsFunc(t.PlaceIDs, func(id int64) bool {
			other := m.byID[id]
			return (ok && id == stored.ID) || (v.IsCountry && other.CountryCode == p.CountryCode)
		}) {
			v.Trips = append(v.Trips, s.tripView(m, t))
		}
	}
	return execute(w, http.StatusOK, s.panel, "panel", v)
}
