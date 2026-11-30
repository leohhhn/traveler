package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/leohhhn/traveler/internal/geo"
	"github.com/leohhhn/traveler/internal/store"
)

const (
	tokyo = "city:1850147"
	osaka = "city:1853909"
	kyoto = "city:1857910"
	host  = "localhost:8080"
)

var data = func() *geo.Data {
	d, err := geo.Load()
	if err != nil {
		panic(err)
	}
	return d
}()

type app struct {
	t *testing.T
	h http.Handler
}

func newApp(t *testing.T) app {
	t.Helper()
	return newAppAt(t, filepath.Join(t.TempDir(), "test.db"))
}

// newAppAt serves the database at path.
func newAppAt(t *testing.T, path string) app {
	t.Helper()
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := New(Config{
		Store: db, Geo: data, Hosts: []string{host},
		Static: fstest.MapFS{"static/dist/app.js": {Data: []byte("//")}},
		Now:    func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) },
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return app{t, h}
}

func (a app) do(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	a.t.Helper()
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
		} else {
			r.Header.Set(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func (a app) want(status int, method, path, body string) string {
	a.t.Helper()
	w := a.do(method, path, body)
	if w.Code != status {
		a.t.Fatalf("%s %s: status %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	return w.Body.String()
}

func (a app) mapState() (countries, cities map[string]string) {
	a.t.Helper()
	var s struct {
		Countries map[string]string
		Cities    []marker
	}
	if err := json.Unmarshal([]byte(a.want(200, "GET", "/api/map", "")), &s); err != nil {
		a.t.Fatal(err)
	}
	cities = map[string]string{}
	for _, c := range s.Cities {
		cities[c.Ref] = c.Status
	}
	return s.Countries, cities
}

func trip(title, start string, places ...string) string {
	b, _ := json.Marshal(tripRequest{Title: title, StartDate: start, Places: places})
	return string(b)
}

func TestTripsDriveVisitedStatus(t *testing.T) {
	a := newApp(t)
	a.want(200, "POST", "/api/places/mark", `{"ref":"`+osaka+`","visited":true,"wishlist":false}`)
	a.want(201, "POST", "/api/trips", trip("Japan", "2024-04", tokyo, osaka, kyoto))

	countries, cities := a.mapState()
	if countries["JP"] != "visited" || cities[tokyo] != "visited" || cities[kyoto] != "visited" {
		t.Fatalf("after create: %v %v", countries, cities)
	}

	// Removing Kyoto reverts it; Osaka keeps its hand mark.
	a.want(200, "PUT", "/api/trips/1", edit(a.revision("1"), "Japan", tokyo))
	if _, cities = a.mapState(); cities[kyoto] != "" || cities[osaka] != "visited" {
		t.Fatalf("after edit: %v", cities)
	}

	// Deleting the trip reverts only what the trip added.
	a.want(200, "DELETE", "/api/trips/1?revision="+a.revision("1"), "")
	countries, cities = a.mapState()
	if len(cities) != 1 || cities[osaka] != "visited" || countries["JP"] != "visited" {
		t.Fatalf("after delete: %v %v", countries, cities)
	}

	a.want(200, "POST", "/api/places/mark", `{"ref":"`+osaka+`","visited":false,"wishlist":false}`)
	if countries, cities = a.mapState(); len(countries) != 0 || len(cities) != 0 {
		t.Fatalf("after unmark: %v %v", countries, cities)
	}
}

func TestUpcomingTripIsPlanned(t *testing.T) {
	a := newApp(t)
	a.want(201, "POST", "/api/trips", trip("Later", "2027", tokyo))
	if countries, cities := a.mapState(); countries["JP"] != "planned" || cities[tokyo] != "planned" {
		t.Fatalf("got %v %v", countries, cities)
	}
}

func TestHandAddedTown(t *testing.T) {
	a := newApp(t)
	body := a.want(200, "POST", "/api/places/mark",
		`{"new":{"name":"Tiny <b>Town</b>","country_code":"RS","lat":44.1,"lng":20.2},"visited":true,"wishlist":false}`)
	if !strings.Contains(body, `"ref":"place:1"`) {
		t.Fatal(body)
	}
	panel := a.want(200, "GET", "/panel?ref=place:1", "")
	if strings.Contains(panel, "<b>") || !strings.Contains(panel, "Tiny &lt;b&gt;") {
		t.Fatal("name is not escaped")
	}
	a.want(201, "POST", "/api/trips", trip("Weekend", "2025", "place:1"))
	body = a.want(200, "POST", "/api/places/mark", `{"ref":"place:1","visited":false,"wishlist":false}`)
	if !strings.Contains(body, `"removed":false`) {
		t.Fatal("a town used by a trip was removed: " + body)
	}
	body = a.want(200, "DELETE", "/api/trips/1?revision="+a.revision("1"), "")
	a.want(400, "GET", "/panel?ref=place:1", "")
}

// Every template is executed, because html/template errors appear at run time.
func TestPagesRender(t *testing.T) {
	a := newApp(t)
	for _, path := range []string{"/", "/places", "/trips", "/trips/new",
		"/panel?ref=country:JP", "/panel?ref=" + tokyo} {
		a.want(200, "GET", path, "")
	}
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":false,"wishlist":true}`)
	a.want(201, "POST", "/api/trips", trip("Japan & <friends>", "2027", tokyo, "country:FR"))
	for path, text := range map[string]string{
		"/": "globe-search", "/places": "Italy", "/trips": "Japan &amp; &lt;friends&gt;",
		"/trips/1": "Upcoming", "/trips/1/edit": `data-ref="` + tokyo + `"`,
		"/trips/new?ref=country:JP":      `data-ref="country:JP"`,
		"/panel?ref=country:JP":          "Japan &amp; &lt;friends&gt;",
		"/panel?ref=" + tokyo:            "Upcoming trip",
		"/api/trips/1":                   "Tokyo",
		"/api/search?q=japan":            "country:JP",
		"/api/cities?bbox=130,30,145,40": tokyo,
	} {
		if body := a.want(200, "GET", path, ""); !strings.Contains(body, text) {
			t.Errorf("%s does not contain %q", path, text)
		}
	}
}

func TestBadRequests(t *testing.T) {
	a := newApp(t)
	for _, c := range []struct {
		status             int
		method, path, body string
	}{
		{404, "GET", "/trips/9", ""},
		{404, "GET", "/trips/abc", ""},
		{404, "DELETE", "/api/trips/9", ""},
		{404, "PUT", "/api/trips/9", trip("x", "2024", tokyo)},
		{400, "GET", "/panel?ref=country:ZZ", ""},
		{400, "GET", "/api/cities?bbox=NaN,0,1,1", ""},
		{400, "POST", "/api/trips", trip("x", "2024")},
		{400, "POST", "/api/trips", trip("x", "yesterday", tokyo)},
		{400, "POST", "/api/trips", trip("x", "2024", "city:1")},
		{400, "POST", "/api/trips", trip("x", "2024", "place:77")},
		{400, "POST", "/api/trips", `{"title":"x","extra":1}`},
		{400, "POST", "/api/trips", trip("x", "2024", tokyo) + "{}"},
		{400, "POST", "/api/places/mark", `{"visited":true}`},
		{400, "POST", "/api/places/mark", `{"new":{"name":"x","country_code":"RS","lat":91,"lng":0},"visited":true}`},
		{413, "POST", "/api/trips", `{"description":"` + strings.Repeat("a", maxBody) + `"}`},
	} {
		a.want(c.status, c.method, c.path, c.body)
	}
	if countries, _ := a.mapState(); len(countries) != 0 {
		t.Errorf("rejected requests left data: %v", countries)
	}
}

func TestSecurity(t *testing.T) {
	a := newApp(t)
	body := trip("x", "2024", tokyo)
	for name, c := range map[string]struct {
		status  int
		headers []string
	}{
		"rebound host":  {421, []string{"Host", "evil.example"}},
		"cross-site":    {403, []string{"Sec-Fetch-Site", "cross-site"}},
		"same-site":     {403, []string{"Sec-Fetch-Site", "same-site"}},
		"foreign":       {403, []string{"Origin", "http://evil.example"}},
		"null origin":   {403, []string{"Origin", "null"}},
		"form post":     {415, []string{"Content-Type", "text/plain"}},
		"our own pages": {201, []string{"Origin", "http://" + host, "Sec-Fetch-Site", "same-origin"}},
	} {
		if w := a.do("POST", "/api/trips", body, c.headers...); w.Code != c.status {
			t.Errorf("%s: status %d, want %d", name, w.Code, c.status)
		}
	}
	w := a.do("GET", "/", "")
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Error("no content security policy")
	}
	a.want(404, "GET", "/static/dist/", "")
}

func TestExportImport(t *testing.T) {
	source := newApp(t)
	source.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":true}`)
	source.want(200, "POST", "/api/places/mark",
		`{"new":{"name":"Hamlet","country_code":"RS","lat":44,"lng":20},"visited":false,"wishlist":true}`)
	source.want(201, "POST", "/api/trips", trip("Japan", "2024", kyoto, tokyo))
	backup := source.want(200, "GET", "/api/export", "")

	target := newApp(t)
	target.want(200, "POST", "/api/import", backup)
	if got := target.want(200, "GET", "/api/export", ""); got != backup {
		t.Fatalf("round trip changed the data:\n%s\n%s", backup, got)
	}

	// A bad file must leave the existing data alone.
	for _, bad := range []string{
		`{}`,
		`{"version":1}`,
		`{"version":2,"places":[],"trips":[]}`,
		strings.Replace(backup, `"country_code":"IT"`, `"country_code":"ZZ"`, 1),
		strings.Replace(backup, `"start_date":"2024"`, `"start_date":"x"`, 1),
	} {
		target.want(400, "POST", "/api/import", bad)
	}
	if got := target.want(200, "GET", "/api/export", ""); got != backup {
		t.Fatal("a rejected import changed the data")
	}
}
