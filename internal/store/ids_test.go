package store

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/leohhhn/traveler/internal/travel"
)

var italy = travel.Place{Kind: travel.KindCountry, CountryCode: "IT", Name: "Italy", Lat: 44, Lng: 11}

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// addBoth inserts a new place and a new trip, which take the next free ids.
func addBoth(s *Store) error {
	town := travel.Place{Kind: travel.KindCity, CountryCode: "RS", Name: "Town", Lat: 44, Lng: 20}
	_, err := s.SaveTrip(context.Background(), travel.Trip{Title: "New", StartDate: "2024"}, []travel.Place{town})
	return err
}

// Earlier versions imported any id, after which SQLite had none left to give.
func TestImportRecoversExhaustedIDs(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	for _, q := range []string{
		`INSERT INTO places (id, kind, country_code, name, lat, lng, wishlist, created_at, updated_at)
			VALUES (?, 'country', 'FR', 'France', 46, 2, 1, '', '')`,
		`INSERT INTO trips (id, title, start_date, created_at, updated_at) VALUES (?, 'Huge', '2024', '', '')`,
	} {
		if _, err := s.db.ExecContext(ctx, q, int64(math.MaxInt64)); err != nil {
			t.Fatal(err)
		}
	}
	if err := addBoth(s); err == nil {
		t.Fatal("the test needs a database that cannot take new rows")
	}

	clean := travel.Snapshot{Places: []travel.Place{{ID: 7, Kind: travel.KindCountry, CountryCode: "IT",
		Name: "Italy", Wishlist: true}}, Trips: []travel.Trip{}}
	if _, err := s.Replace(ctx, clean); err != nil {
		t.Fatal(err)
	}
	if err := addBoth(s); err != nil {
		t.Fatalf("after a clean import: %v", err)
	}
}

// An import must not lower the counters, so ids are not handed out again.
func TestImportKeepsIDCounters(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	for range 3 {
		if err := addBoth(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Replace(ctx, travel.Snapshot{}); err != nil {
		t.Fatal(err)
	}
	if err := addBoth(s); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Places[0].ID != 4 || snap.Trips[0].ID != 4 {
		t.Errorf("place %d, trip %d, want 4 and 4", snap.Places[0].ID, snap.Trips[0].ID)
	}
}
