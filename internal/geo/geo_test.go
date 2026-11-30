package geo

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"
)

func load(t *testing.T) *Data {
	t.Helper()
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSearchCities(t *testing.T) {
	d := load(t)
	for query, country := range map[string]string{
		"tokyo": "JP", "Osaka": "JP", "kyoto": "JP", "paris": "FR", "cologne": "DE",
		"sao paulo": "BR", "são paulo": "BR", "belgrade": "RS",
	} {
		got := d.SearchCities(query, 10)
		if len(got) == 0 || got[0].CountryCode != country {
			t.Errorf("%q: first result %+v, want country %s", query, got[:min(1, len(got))], country)
		}
	}
	if got := d.SearchCities("a", 10); got != nil {
		t.Errorf("one letter returned %d results", len(got))
	}
	if got := d.SearchCities("san", 10); len(got) != 10 {
		t.Errorf("limit not applied: %d", len(got))
	}
}

// Small towns that the basemap labels must be searchable.
func TestSearchSmallTowns(t *testing.T) {
	d := load(t)
	for query, country := range map[string]string{"rovinj": "HR", "vodnjan": "HR"} {
		got := d.SearchCities(query, 10)
		if len(got) == 0 || got[0].CountryCode != country {
			t.Errorf("%q: got %+v, want a first result in %s", query, got[:min(1, len(got))], country)
		}
	}
}

// Names with Croatian and Serbian letters are found as written and without the
// diacritics.
func TestSearchDiacritics(t *testing.T) {
	d := load(t)
	for _, c := range []struct {
		name, country string
		queries       []string
	}{
		{"Čakovec", "HR", []string{"Čakovec", "čakovec", "ČAKOVEC", "cakovec"}},
		{"Poreč", "HR", []string{"poreč", "porec"}},
		{"Šibenik", "HR", []string{"šibenik", "sibenik"}},
		{"Požega", "HR", []string{"požega", "pozega"}},
		{"Čačak", "RS", []string{"čačak", "cacak"}},
		{"Užice", "RS", []string{"užice", "uzice"}},
		{"Aranđelovac", "RS", []string{"aranđelovac", "arandelovac", "arandjelovac"}},
		{"Đakovo", "HR", []string{"đakovo", "dakovo", "djakovo", "Djak"}},
		{"Inđija", "RS", []string{"inđija", "indija", "indjija"}},
	} {
		for _, q := range c.queries {
			found := false
			for _, city := range d.SearchCities(q, 10) {
				found = found || (city.Name == c.name && city.CountryCode == c.country)
			}
			if !found {
				t.Errorf("%q does not find %s (%s)", q, c.name, c.country)
			}
		}
	}
}

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"Čćšžđ": "ccszd", "ŠIBENIK": "sibenik", "S\u030cibenik": "sibenik", "İzmir": "izmir",
		"Straße": "strasse", "Tokyo": "tokyo", "東京": "東京",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCitiesAreOrderedByPopulation(t *testing.T) {
	got := load(t).CitiesIn(-180, -90, 180, 90, 1000)
	for i := 1; i < len(got); i++ {
		if got[i].Population > got[i-1].Population {
			t.Fatalf("%s comes after the smaller %s", got[i].Name, got[i-1].Name)
		}
	}
}

func TestCitiesInAcrossAntimeridian(t *testing.T) {
	got := load(t).CitiesIn(170, -50, -170, 0, 100)
	if len(got) == 0 {
		t.Fatal("no cities found")
	}
	for _, c := range got {
		if c.Lng < 170 && c.Lng > -170 {
			t.Errorf("%s at %v is outside the box", c.Name, c.Lng)
		}
	}
}

func TestEveryShapeHasAKnownCountry(t *testing.T) {
	d := load(t)
	zr, err := gzip.NewReader(bytes.NewReader(ShapesGzip))
	if err != nil {
		t.Fatal(err)
	}
	var fc struct {
		Features []struct {
			Properties struct{ Code, Name string }
		}
	}
	if err := json.NewDecoder(zr).Decode(&fc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range fc.Features {
		code := f.Properties.Code
		seen[code] = true
		if code == "" {
			if f.Properties.Name != "Siachen Glacier" {
				t.Errorf("%s has no country code", f.Properties.Name)
			}
		} else if _, ok := d.Country(code); !ok {
			t.Errorf("%s has unknown code %s", f.Properties.Name, code)
		}
	}
	// Natural Earth leaves ISO_A2 empty for some of these.
	for _, code := range []string{"FR", "NO", "XK", "TW", "VA", "SG", "JP"} {
		if !seen[code] {
			t.Errorf("no shape for %s", code)
		}
	}
}
