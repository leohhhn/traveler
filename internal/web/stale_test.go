package web

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var revisionAttr = regexp.MustCompile(`data-revision="([^"]*)"`)

// revision reads a trip's revision from its edit page, as the browser gets it.
// It is empty if the page has none.
func (a app) revision(id string) string {
	a.t.Helper()
	m := revisionAttr.FindStringSubmatch(a.want(200, "GET", "/trips/"+id+"/edit", ""))
	if m == nil {
		return ""
	}
	return m[1]
}

// edit is the body of a PUT from a page that holds the given revision.
func edit(revision, title string, places ...string) string {
	body := map[string]any{"title": title, "start_date": "2024", "places": places}
	if revision != "" {
		body["revision"] = revision
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// stale sends a request that must be refused as out of date and change nothing.
func (a app) stale(method, path, body string) {
	a.t.Helper()
	before := a.want(200, "GET", "/api/export", "")
	w := a.do(method, path, body)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "reload") {
		a.t.Errorf("%s %s: status %d, want 409 asking to reload: %.200s", method, path, w.Code, w.Body)
	}
	if after := a.want(200, "GET", "/api/export", ""); after != before {
		a.t.Errorf("%s %s changed the data:\n%s\n%s", method, path, before, after)
	}
}

// Import reuses ids, so a page opened earlier must not touch what now has them.
func TestStaleTripAfterImport(t *testing.T) {
	other := newApp(t)
	other.want(201, "POST", "/api/trips", trip("Other", "2020", osaka))
	otherBackup := other.want(200, "GET", "/api/export", "")

	a := newApp(t)
	a.want(201, "POST", "/api/trips", trip("Japan", "2024", tokyo))
	own := a.want(200, "GET", "/api/export", "")

	// A different trip 1, and the very same file: timestamps are identical in
	// the second case, yet the page is out of date in both.
	for name, backup := range map[string]string{"other file": otherBackup, "same file": own} {
		t.Run(name, func(t *testing.T) {
			a := app{t, a.h}
			a.want(200, "POST", "/api/import", own)
			old := a.revision("1")
			a.want(200, "POST", "/api/import", backup)
			a.stale("PUT", "/api/trips/1", edit(old, "Overwritten", kyoto))
			a.stale("DELETE", "/api/trips/1?revision="+old, "")
			// A freshly loaded page works.
			a.want(200, "PUT", "/api/trips/1", edit(a.revision("1"), "Fresh", kyoto))
		})
	}

	// The trip may be gone altogether.
	old := a.revision("1")
	a.want(200, "POST", "/api/import", `{"version":1,"places":[],"trips":[]}`)
	a.stale("PUT", "/api/trips/1", edit(old, "Gone", kyoto))
	a.stale("DELETE", "/api/trips/1?revision="+old, "")
}

func TestStaleTripAfterEdit(t *testing.T) {
	a := newApp(t)
	a.want(201, "POST", "/api/trips", trip("Japan", "2024", tokyo))
	first := a.revision("1")
	var saved struct{ Revision string }
	body := a.want(200, "PUT", "/api/trips/1", edit(first, "Second", tokyo))
	if err := json.Unmarshal([]byte(body), &saved); err != nil {
		t.Fatal(err)
	}
	// Both saves fall within the same second.
	if saved.Revision == "" || saved.Revision == first || saved.Revision != a.revision("1") {
		t.Errorf("revision %q after %q, page has %q", saved.Revision, first, a.revision("1"))
	}
	a.stale("PUT", "/api/trips/1", edit(first, "Lost update", kyoto))
	a.stale("DELETE", "/api/trips/1?revision="+first, "")

	// The trip page carries the revision for its delete button.
	if page := a.want(200, "GET", "/trips/1", ""); !strings.Contains(page, `data-revision="`+saved.Revision+`"`) {
		t.Error("no revision on the trip page")
	}
	if api := a.want(200, "GET", "/api/trips/1", ""); !strings.Contains(api, `"revision":"`+saved.Revision+`"`) {
		t.Error("no revision in the API: " + api)
	}
	a.want(200, "DELETE", "/api/trips/1?revision="+saved.Revision, "")
}

func TestTripChangeNeedsRevision(t *testing.T) {
	a := newApp(t)
	a.want(201, "POST", "/api/trips", trip("Japan", "2024", tokyo))
	before := a.want(200, "GET", "/api/export", "")
	a.want(400, "PUT", "/api/trips/1", edit("", "No revision", kyoto))
	a.want(400, "DELETE", "/api/trips/1", "")
	if after := a.want(200, "GET", "/api/export", ""); after != before {
		t.Error("a request without a revision changed the data")
	}
}

// Hand-added towns are referred to by row id, which an import reuses.
func TestStalePlaceRefAfterImport(t *testing.T) {
	town := func(name string) string {
		return `{"new":{"name":"` + name + `","country_code":"RS","lat":44,"lng":20},"visited":true,"wishlist":false}`
	}
	other := newApp(t)
	other.want(200, "POST", "/api/places/mark", town("Elsewhere"))
	backup := other.want(200, "GET", "/api/export", "")

	a := newApp(t)
	a.want(200, "POST", "/api/places/mark", town("Mine"))
	old := "place:1"
	a.want(200, "GET", "/panel?ref="+old, "")

	for i := range 2 {
		a.want(200, "POST", "/api/import", backup)
		var results []searchResult
		if err := json.Unmarshal([]byte(a.want(200, "GET", "/api/search?q=elsewhere", "")), &results); err != nil {
			t.Fatal(err)
		}
		fresh := results[0].Ref
		if fresh == old {
			t.Errorf("import %d: the ref %q did not change", i, fresh)
		}
		a.stale("POST", "/api/places/mark", `{"ref":"`+old+`","visited":false,"wishlist":false}`)
		a.stale("POST", "/api/places/mark", `{"ref":"`+old+`","visited":true,"wishlist":true}`)
		a.stale("POST", "/api/trips", trip("Wrong town", "2024", old))
		for _, path := range []string{"/panel?ref=" + old, "/trips/new?ref=" + old} {
			a.want(409, "GET", path, "")
		}

		// The current ref works everywhere, including for a new town.
		a.want(200, "GET", "/panel?ref="+fresh, "")
		body := a.want(200, "POST", "/api/places/mark", `{"ref":"`+fresh+`","visited":true,"wishlist":true}`)
		if !strings.Contains(body, `"ref":"`+fresh+`"`) || !strings.Contains(body, `"removed":false`) {
			t.Error(body)
		}
		var added struct{ Ref string }
		if err := json.Unmarshal([]byte(a.want(200, "POST", "/api/places/mark", town("Added"))), &added); err != nil {
			t.Fatal(err)
		}
		a.want(200, "GET", "/panel?ref="+added.Ref, "")
		body = a.want(200, "POST", "/api/places/mark", `{"ref":"`+added.Ref+`","visited":false,"wishlist":false}`)
		if !strings.Contains(body, `"removed":true`) {
			t.Error(body)
		}
		old = fresh
	}
}
