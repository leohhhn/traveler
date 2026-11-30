package web

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// search returns the raw JSON objects by ref, so that absent fields show.
func (a app) search(q string) map[string]map[string]any {
	a.t.Helper()
	var list []map[string]any
	body := a.want(200, "GET", "/api/search?q="+url.QueryEscape(q), "")
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		a.t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, r := range list {
		out[r["ref"].(string)] = r
	}
	return out
}

func (a app) wantLabels(q, ref string, visited, wishlist bool, status string) {
	a.t.Helper()
	r, ok := a.search(q)[ref]
	if !ok {
		a.t.Errorf("%q: no result %s", q, ref)
		return
	}
	// Comparing with the untyped values fails if a field is left out.
	if r["marked_visited"] != visited || r["wishlist"] != wishlist || r["status"] != status {
		a.t.Errorf("%q %s: marked_visited=%v wishlist=%v status=%v, want %v %v %q",
			q, ref, r["marked_visited"], r["wishlist"], r["status"], visited, wishlist, status)
	}
}

func TestSearchLabels(t *testing.T) {
	a := newApp(t)
	// Nothing stored: every field is still there.
	a.wantLabels("japan", "country:JP", false, false, "")
	a.wantLabels("tokyo", tokyo, false, false, "")

	a.want(200, "POST", "/api/places/mark",
		`{"new":{"name":"Šumski Zaselak","country_code":"RS","lat":44,"lng":20},"visited":false,"wishlist":true}`)
	a.wantLabels("sumski", "place:1", false, true, "wishlist")
	// A city wishlist does not colour its country.
	a.wantLabels("serbia", "country:RS", false, false, "")

	// A past trip: visited by calculation, not by hand. The country follows.
	a.want(201, "POST", "/api/trips", trip("Japan", "2024", tokyo))
	a.wantLabels("tokyo", tokyo, false, false, "visited")
	a.wantLabels("japan", "country:JP", false, false, "visited")

	a.want(201, "POST", "/api/trips", trip("Later", "2027", osaka))
	a.wantLabels("osaka", osaka, false, false, "planned")

	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":true}`)
	a.wantLabels("italy", "country:IT", true, true, "visited")

	// A visited city makes its country visited, keeping the country's wishlist.
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:HR","visited":false,"wishlist":true}`)
	a.want(200, "POST", "/api/places/mark", `{"ref":"city:3191518","visited":true,"wishlist":false}`)
	a.wantLabels("rovinj", "city:3191518", true, false, "visited")
	a.wantLabels("croatia", "country:HR", false, true, "visited")
}

// A saved city stays usable when a newer dataset no longer lists it.
// stands for any such id; here it is a district that is filtered out.
func TestStoredCityMissingFromDataset(t *testing.T) {
	const ref = "city:2970479" // Paris 15 Vaugirard
	if _, ok := data.City(2970479); ok {
		t.Fatal("the test needs an id that is not in the dataset")
	}
	a := newApp(t)
	a.want(200, "POST", "/api/import", `{"version":1,"places":[{"id":1,"kind":"city","country_code":"FR",
		"geonames_id":2970479,"name":"Paris 15 Vaugirard","lat":48.84,"lng":2.29,"marked_visited":true,
		"wishlist":false,"created_at":"","updated_at":""}],"trips":[]}`)
	a.wantLabels("vaugirard", ref, true, false, "visited")
	if panel := a.want(200, "GET", "/panel?ref="+ref, ""); !strings.Contains(panel, "Vaugirard") ||
		strings.Contains(panel, "added by you") {
		t.Error("wrong panel: " + panel)
	}
	a.want(201, "POST", "/api/trips", trip("Paris", "2024", ref))
	a.want(200, "POST", "/api/places/mark", `{"ref":"`+ref+`","visited":true,"wishlist":true}`)
	a.wantLabels("vaugirard", ref, true, true, "visited")
}
