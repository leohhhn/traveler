package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/leohhhn/traveler/internal/geo"
	"github.com/leohhhn/traveler/internal/store"
	"github.com/leohhhn/traveler/internal/travel"
)

const (
	maxBody   = 64 << 10
	maxImport = travel.MaxBackupBytes
)

// readJSON decodes exactly one JSON value with no unknown fields.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, next := dec.Token(); next != io.EOF {
			err = errors.New("unexpected data after the JSON value")
		}
	}
	var tooLarge *http.MaxBytesError
	if err == nil || errors.As(err, &tooLarge) {
		return err
	}
	return travel.Invalidf("bad JSON: %v", err)
}

// marker is a place drawn on the globe or offered in search results.
type marker struct {
	Ref    string  `json:"ref"`
	Name   string  `json:"name"`
	Detail string  `json:"detail,omitempty"`
	Lat    float64 `json:"lat"`
	Lng    float64 `json:"lng"`
	Status string  `json:"status,omitempty"`
}

// searchResult is a place offered by search, with what is needed to label it
// there and then. Every field is always sent.
type searchResult struct {
	marker
	Status        string `json:"status"` // calculated; replaces marker's optional field
	MarkedVisited bool   `json:"marked_visited"`
	Wishlist      bool   `json:"wishlist"` // set by hand
}

// searchResult adds the user's marks and status to a result.
func (m *model) searchResult(r marker) searchResult {
	out := searchResult{marker: r}
	p, stored := m.byRef[r.Ref]
	if stored {
		out.MarkedVisited, out.Wishlist = p.MarkedVisited, p.Wishlist
		out.Status = m.ByPlace[p.ID].Class()
	}
	// A country's status includes its cities and trips, stored itself or not.
	if code, ok := strings.CutPrefix(r.Ref, "country:"); ok {
		out.Status = m.Countries[code].Class()
	}
	return out
}

func (s *server) mapState(w http.ResponseWriter, r *http.Request) error {
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	countries := map[string]string{}
	for code, st := range m.Countries {
		if class := st.Class(); class != "" {
			countries[code] = class
		}
	}
	cities := []marker{}
	for _, p := range m.Places {
		if p.Kind == travel.KindCity {
			cities = append(cities, marker{Ref: p.Ref(), Name: p.Name, Lat: p.Lat, Lng: p.Lng,
				Status: m.ByPlace[p.ID].Class()})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"countries": countries, "cities": cities})
	return nil
}

func (s *server) search(w http.ResponseWriter, r *http.Request) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 100 {
		return travel.Invalidf("the search text is too long")
	}
	results := []searchResult{}
	if folded := geo.Fold(q); folded != "" {
		m, err := s.load(r.Context())
		if err != nil {
			return err
		}
		add := func(r marker) { results = append(results, m.searchResult(r)) }
		for _, c := range s.Geo.SearchCountries(q, 5) {
			add(marker{Ref: "country:" + c.Code, Name: c.Name, Detail: "Country", Lat: c.Lat, Lng: c.Lng})
		}
		// Saved cities that the dataset search cannot return: hand-added towns,
		// and cities that a newer dataset no longer lists.
		for _, p := range m.Places {
			if p.Kind != travel.KindCity || !strings.Contains(geo.Fold(p.Name), folded) {
				continue
			}
			if _, listed := s.Geo.City(p.GeonamesID); listed {
				continue
			}
			detail := s.countryName(p.CountryCode)
			if p.GeonamesID == 0 {
				detail = "Added by you · " + detail
			}
			add(marker{Ref: p.Ref(), Name: p.Name, Detail: detail, Lat: p.Lat, Lng: p.Lng})
		}
		for _, c := range s.Geo.SearchCities(q, 10) {
			add(marker{Ref: "city:" + strconv.FormatInt(c.ID, 10), Name: c.Name,
				Detail: s.countryName(c.CountryCode) + " · " + population(c.Population), Lat: c.Lat, Lng: c.Lng})
		}
	}
	writeJSON(w, http.StatusOK, results)
	return nil
}

func population(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM people", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%dk people", n/1000)
	}
	return "city"
}

// cities returns the largest cities in view, so they can be clicked.
func (s *server) cities(w http.ResponseWriter, r *http.Request) error {
	parts := strings.Split(r.URL.Query().Get("bbox"), ",")
	var box [4]float64
	if len(parts) != len(box) {
		return travel.Invalidf("bbox must be west,south,east,north")
	}
	for i, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return travel.Invalidf("bbox must be west,south,east,north")
		}
		box[i] = v
	}
	results := []marker{}
	for _, c := range s.Geo.CitiesIn(box[0], box[1], box[2], box[3], 120) {
		results = append(results, marker{Ref: "city:" + strconv.FormatInt(c.ID, 10), Name: c.Name,
			Lat: c.Lat, Lng: c.Lng})
	}
	writeJSON(w, http.StatusOK, results)
	return nil
}

func (s *server) tripPlaces(w http.ResponseWriter, r *http.Request) error {
	m, t, err := s.loadTrip(r)
	if err != nil {
		return err
	}
	places := []marker{}
	for _, id := range t.PlaceIDs {
		p := m.byID[id]
		places = append(places, marker{Ref: p.Ref(), Name: p.Name, Lat: p.Lat, Lng: p.Lng})
	}
	writeJSON(w, http.StatusOK, map[string]any{"title": t.Title, "revision": t.Revision, "places": places})
	return nil
}

type markRequest struct {
	Ref string `json:"ref"`
	// New describes a hand-added town and is used when Ref is empty.
	New *struct {
		Name        string  `json:"name"`
		CountryCode string  `json:"country_code"`
		Lat         float64 `json:"lat"`
		Lng         float64 `json:"lng"`
	} `json:"new"`
	// Both marks are required: an omitted one must not be read as "off", which
	// could delete the place.
	Visited  *bool `json:"visited"`
	Wishlist *bool `json:"wishlist"`
}

func (s *server) mark(w http.ResponseWriter, r *http.Request) error {
	var req markRequest
	if err := readJSON(w, r, maxBody, &req); err != nil {
		return err
	}
	if req.Visited == nil || req.Wishlist == nil {
		return travel.Invalidf("send both visited and wishlist")
	}
	visited, wishlist := *req.Visited, *req.Wishlist
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	var p travel.Place
	switch {
	case req.Ref != "" && req.New == nil:
		if p, err = s.resolve(m, req.Ref); err != nil {
			return err
		}
	case req.Ref == "" && req.New != nil:
		name, err := travel.ValidateName(req.New.Name)
		if err != nil {
			return err
		}
		if _, ok := s.Geo.Country(req.New.CountryCode); !ok {
			return travel.Invalidf("unknown country %q", req.New.CountryCode)
		}
		if !travel.ValidCoordinates(req.New.Lat, req.New.Lng) {
			return travel.Invalidf("the coordinates are off the globe")
		}
		if !visited && !wishlist {
			return travel.Invalidf("mark a new town as visited or want to go")
		}
		p = travel.Place{Kind: travel.KindCity, CountryCode: req.New.CountryCode, Name: name,
			Lat: req.New.Lat, Lng: req.New.Lng}
	default:
		return travel.Invalidf("send either ref or new")
	}
	saved, err := s.Store.Mark(r.Context(), p, visited, wishlist)
	if err != nil {
		return err
	}
	ref := req.Ref
	if ref == "" {
		ref = saved.Ref()
	}
	// A hand-added town disappears once nothing refers to it.
	after, err := s.load(r.Context())
	if err != nil {
		return err
	}
	_, exists := after.byRef[ref]
	writeJSON(w, http.StatusOK, map[string]any{"ref": ref, "removed": p.Kind == travel.KindCity &&
		p.GeonamesID == 0 && !exists, "country_code": p.CountryCode})
	return nil
}

type tripRequest struct {
	Title       string   `json:"title"`
	StartDate   string   `json:"start_date"`
	EndDate     string   `json:"end_date"`
	Description string   `json:"description"`
	Places      []string `json:"places"`
	// Revision is the trip's revision the change is based on; required by PUT.
	Revision string `json:"revision"`
}

// saveTrip handles both creation (POST) and replacement (PUT).
func (s *server) saveTrip(w http.ResponseWriter, r *http.Request) error {
	var id int64
	status := http.StatusCreated
	if r.Method == http.MethodPut {
		var err error
		if id, err = pathID(r); err != nil {
			return err
		}
		status = http.StatusOK
	}
	var req tripRequest
	if err := readJSON(w, r, maxBody, &req); err != nil {
		return err
	}
	m, err := s.load(r.Context())
	if err != nil {
		return err
	}
	places := make([]travel.Place, 0, len(req.Places))
	for _, ref := range req.Places {
		p, err := s.resolve(m, ref)
		if err != nil {
			return err
		}
		places = append(places, p)
	}
	saved, err := s.Store.SaveTrip(r.Context(), travel.Trip{ID: id, Title: req.Title, StartDate: req.StartDate,
		EndDate: req.EndDate, Description: req.Description, Revision: req.Revision}, places)
	if errors.Is(err, store.ErrNotFound) && r.Method == http.MethodPost {
		err = travel.Invalidf("one of the places no longer exists")
	}
	if err != nil {
		return err
	}
	writeJSON(w, status, map[string]any{"id": saved.ID, "revision": saved.Revision})
	return nil
}

func (s *server) deleteTrip(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteTrip(r.Context(), id, r.URL.Query().Get("revision")); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	return nil
}

func (s *server) export(w http.ResponseWriter, r *http.Request) error {
	snap, err := s.Store.Snapshot(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="traveler-%s.json"`, s.Now().Format("2006-01-02")))
	writeJSON(w, http.StatusOK, travel.Backup{Version: travel.BackupVersion, Snapshot: snap})
	return nil
}

// importBackup replaces all data with the contents of a backup file, after
// saving the old data next to the database.
func (s *server) importBackup(w http.ResponseWriter, r *http.Request) error {
	var b travel.Backup
	if err := readJSON(w, r, maxImport, &b); err != nil {
		return err
	}
	if err := b.Validate(func(code string) bool { _, ok := s.Geo.Country(code); return ok }); err != nil {
		return err
	}
	saved, err := s.Store.Replace(r.Context(), b.Snapshot)
	if err != nil {
		return err
	}
	if saved != "" {
		s.Log.Info("saved the data replaced by an import", "file", saved)
	}
	writeJSON(w, http.StatusOK, importResult{Places: len(b.Places), Trips: len(b.Trips), Backup: saved})
	return nil
}

type importResult struct {
	Places int `json:"places"`
	Trips  int `json:"trips"`
	// Backup is the server's file holding the replaced data. It is absent if
	// there was no data to save.
	Backup string `json:"backup,omitempty"`
}
