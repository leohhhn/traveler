// Package geo serves the read-only country and city reference data.
package geo

import (
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var (
	//go:embed data/countries.json
	countriesJSON []byte
	//go:embed data/cities.tsv.gz
	citiesGz []byte
	// ShapesGzip is the gzipped GeoJSON of country outlines. Each feature has
	// "code" and "name" properties; code is empty for unassigned areas.
	//
	//go:embed data/shapes.geojson.gz
	ShapesGzip []byte
)

// Country is a country or territory with an ISO 3166-1 alpha-2 code.
type Country struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Continent string  `json:"continent"`
	Lat       float64 `json:"lat"`
	Lng       float64 `json:"lng"`
	HasPoint  bool    `json:"has_point"`
}

// City is a GeoNames populated place.
type City struct {
	ID          int64
	Name        string
	CountryCode string
	Lat, Lng    float64
	Population  int

	folded string // Fold(Name)
	ascii  string // another plain spelling, or empty if it adds nothing
	alts   string // ",a,b,c," for exact and prefix matches
}

// Data is the loaded reference data. It is safe for concurrent reads.
type Data struct {
	countries map[string]Country
	sorted    []Country
	cities    []City // by population, largest first
	byID      map[int64]int
}

// Load parses the embedded data.
func Load() (*Data, error) {
	d := &Data{countries: map[string]Country{}}
	if err := json.Unmarshal(countriesJSON, &d.sorted); err != nil {
		return nil, fmt.Errorf("countries: %w", err)
	}
	for _, c := range d.sorted {
		d.countries[c.Code] = c
	}
	sort.Slice(d.sorted, func(i, j int) bool { return d.sorted[i].Name < d.sorted[j].Name })

	if err := d.loadCities(); err != nil {
		return nil, fmt.Errorf("cities: %w", err)
	}
	return d, nil
}

// loadCities parses the tab-separated city list. It runs at every start, so it
// avoids allocating more than it keeps.
func (d *Data) loadCities() error {
	zr, err := gzip.NewReader(bytes.NewReader(citiesGz))
	if err != nil {
		return err
	}
	var text strings.Builder
	if _, err := io.Copy(&text, zr); err != nil {
		return err
	}
	// Searches stop at the first matches, so the largest cities go first. The
	// lines are ordered before parsing because they are cheaper to move.
	type row struct {
		population int
		line       string
	}
	all := text.String()
	rows := make([]row, 0, strings.Count(all, "\n"))
	for line := range strings.SplitSeq(strings.TrimSuffix(all, "\n"), "\n") {
		field := line
		for range 6 {
			_, field, _ = strings.Cut(field, "\t")
		}
		field, _, _ = strings.Cut(field, "\t")
		population, err := strconv.Atoi(field)
		if err != nil {
			return fmt.Errorf("bad row %q", line)
		}
		rows = append(rows, row{population, line})
	}
	slices.SortStableFunc(rows, func(a, b row) int { return cmp.Compare(b.population, a.population) })

	d.cities = make([]City, 0, len(rows))
	for _, r := range rows {
		line := r.line
		var f [8]string
		tail, more := line, true
		for i := range f {
			if !more {
				return fmt.Errorf("bad row %q", line)
			}
			f[i], tail, more = strings.Cut(tail, "\t")
		}
		id, err1 := strconv.ParseInt(f[0], 10, 64)
		lat, err2 := strconv.ParseFloat(f[4], 64)
		lng, err3 := strconv.ParseFloat(f[5], 64)
		country, known := d.countries[f[3]]
		if more || !known || err1 != nil || err2 != nil || err3 != nil {
			return fmt.Errorf("bad row %q", line)
		}
		// Strings are copied so that the file's text can be freed.
		c := City{ID: id, Name: strings.Clone(f[1]), CountryCode: country.Code,
			Lat: lat, Lng: lng, Population: r.population}
		c.folded = Fold(c.Name)
		ascii := strings.ToLower(f[2])
		// Đ is also written "dj" in these countries, where GeoNames' own plain
		// spelling ("GJakovo") is not one that people type.
		switch c.CountryCode {
		case "BA", "HR", "ME", "RS":
			if lower := strings.ToLower(c.Name); strings.Contains(lower, "đ") {
				ascii = Fold(strings.ReplaceAll(lower, "đ", "dj"))
			}
		}
		if ascii != c.folded {
			c.ascii = strings.Clone(ascii)
		}
		if f[7] != "" {
			c.alts = "," + f[7] + ","
		}
		d.cities = append(d.cities, c)
	}
	d.byID = make(map[int64]int, len(d.cities))
	for i, c := range d.cities {
		d.byID[c.ID] = i
	}
	return nil
}

// Country looks up a country by code.
func (d *Data) Country(code string) (Country, bool) {
	c, ok := d.countries[code]
	return c, ok
}

// City looks up a city by GeoNames id.
func (d *Data) City(id int64) (City, bool) {
	i, ok := d.byID[id]
	if !ok {
		return City{}, false
	}
	return d.cities[i], true
}

// SearchCountries returns countries whose name matches q, best first.
func (d *Data) SearchCountries(q string, limit int) []Country {
	q = Fold(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	var prefix, within []Country
	for _, c := range d.sorted {
		switch name := Fold(c.Name); {
		case strings.HasPrefix(name, q):
			prefix = append(prefix, c)
		case strings.Contains(name, q):
			within = append(within, c)
		}
	}
	return head(append(prefix, within...), limit)
}

// SearchCities returns cities whose name matches q, ignoring case and Latin
// diacritics. Exact matches come first, then name prefixes, then other names,
// then substrings; each group is ordered by population.
func (d *Data) SearchCities(q string, limit int) []City {
	q = Fold(strings.TrimSpace(q))
	if len([]rune(q)) < 2 {
		return nil
	}
	altExact, altPrefix := ","+q+",", ","+q
	var groups [4][]City
	for i := range d.cities {
		c := &d.cities[i]
		other := c.ascii != ""
		g := -1
		switch {
		case c.folded == q || c.ascii == q || (c.alts != "" && strings.Contains(c.alts, altExact)):
			g = 0
		case strings.HasPrefix(c.folded, q) || (other && strings.HasPrefix(c.ascii, q)):
			g = 1
		case c.alts != "" && strings.Contains(c.alts, altPrefix):
			g = 2
		case strings.Contains(c.folded, q) || (other && strings.Contains(c.ascii, q)):
			g = 3
		}
		if g >= 0 && len(groups[g]) < limit {
			groups[g] = append(groups[g], *c)
		}
	}
	var out []City
	for _, g := range groups {
		out = append(out, g...)
	}
	return head(out, limit)
}

// CitiesIn returns the largest cities inside the box. West may be greater than
// east when the box crosses the antimeridian.
func (d *Data) CitiesIn(west, south, east, north float64, limit int) []City {
	var out []City
	for _, c := range d.cities {
		inLng := c.Lng >= west && c.Lng <= east
		if west > east {
			inLng = c.Lng >= west || c.Lng <= east
		}
		if inLng && c.Lat >= south && c.Lat <= north {
			if out = append(out, c); len(out) == limit {
				break
			}
		}
	}
	return out
}

func head[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}
