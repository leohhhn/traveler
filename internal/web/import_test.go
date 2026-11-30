package web

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/leohhhn/traveler/internal/travel"
)

func (a app) backup() travel.Backup {
	a.t.Helper()
	var b travel.Backup
	if err := json.Unmarshal([]byte(a.want(200, "GET", "/api/export", "")), &b); err != nil {
		a.t.Fatal(err)
	}
	return b
}

// testdata/export-v1.json was written by the version before revisions, renumbering
// and snapshots.
func TestImportsEarlierExport(t *testing.T) {
	file, err := os.ReadFile("testdata/export-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t)
	a.want(200, "POST", "/api/import", string(file))
	if got := a.want(200, "GET", "/api/export", ""); got != string(file) {
		t.Fatalf("round trip changed the data:\n%s\n%s", file, got)
	}
}

// Huge ids would use up the database's id counters. They are renumbered, not
// refused, so that an export from an affected database can still be restored.
func TestImportBoundsIDs(t *testing.T) {
	const huge = `{"version":1,"places":[
		{"id":9223372036854775807,"kind":"country","country_code":"IT","name":"Italy","lat":44,"lng":11,"marked_visited":true},
		{"id":3,"kind":"city","country_code":"RS","name":"Hamlet","lat":44,"lng":20,"wishlist":true},
		{"id":9000000000000000000,"kind":"country","country_code":"FR","name":"France","lat":46,"lng":2}],
		"trips":[
		{"id":9223372036854775807,"title":"Last","start_date":"2024","place_ids":[9000000000000000000,9223372036854775807,3]},
		{"id":2,"title":"First","start_date":"2023","place_ids":[3]}]}`
	a := newApp(t)
	a.want(200, "POST", "/api/import", huge)

	// Later inserts work.
	a.want(200, "POST", "/api/places/mark",
		`{"new":{"name":"After","country_code":"RS","lat":44,"lng":20},"visited":true,"wishlist":false}`)
	a.want(201, "POST", "/api/trips", trip("After", "2025", tokyo))

	b := a.backup()
	names := map[int64]string{}
	for _, p := range b.Places {
		if p.ID <= 0 || p.ID > 100 {
			t.Errorf("place %s has id %d", p.Name, p.ID)
		}
		names[p.ID] = p.Name
	}
	trips := map[string]string{}
	var order []string
	for _, tr := range b.Trips { // listed by id
		if tr.ID <= 0 || tr.ID > 100 {
			t.Errorf("trip %s has id %d", tr.Title, tr.ID)
		}
		var places []string
		for _, id := range tr.PlaceIDs {
			places = append(places, names[id])
		}
		trips[tr.Title] = strings.Join(places, ",")
		order = append(order, tr.Title)
	}
	// Each trip still lists the same places, and the order of ids is kept.
	if trips["Last"] != "France,Italy,Hamlet" || trips["First"] != "Hamlet" || trips["After"] != "Tokyo" {
		t.Errorf("trips: %v", trips)
	}
	if got := strings.Join(order, ","); got != "First,Last,After" {
		t.Errorf("trip order: %s", got)
	}
}
