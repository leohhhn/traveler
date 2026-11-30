package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leohhhn/traveler/internal/travel"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) travel.Snapshot {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// Copying only the database file while the app runs must copy all the data.
func TestMainFileCopyIsComplete(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, err := s.Mark(ctx, italy, true, false); err != nil {
		t.Fatal(err)
	}
	if err := addBoth(s); err != nil {
		t.Fatal(err)
	}
	want, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	copied := filepath.Join(t.TempDir(), "copy.db")
	copyFile(t, s.path, copied) // while s is open
	if got := load(t, copied); !reflect.DeepEqual(got, want) {
		t.Errorf("the copy has %d places and %d trips, want %d and %d",
			len(got.Places), len(got.Trips), len(want.Places), len(want.Trips))
	}
}

// oldDatabase creates a populated database as the first version left it: schema
// 1 in WAL mode. The returned connection is still open, so the data is only in
// the -wal file.
func oldDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	schema, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		string(schema),
		`PRAGMA user_version = 1`,
		`INSERT INTO places VALUES (1, 'country', 'IT', NULL, 'Italy', 44, 11, 1, 1, 'a', 'b'),
			(2, 'city', 'RS', NULL, 'Hamlet', 44, 20, 0, 0, 'c', 'd')`,
		`INSERT INTO trips VALUES (1, 'One', '2024', '', 'text', 'e', 'f'), (5, 'Five', '2027', '', '', 'g', 'h')`,
		`INSERT INTO trip_places VALUES (1, 2, 0), (1, 1, 1), (5, 1, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestUpgradePopulatedDatabase(t *testing.T) {
	ctx := context.Background()
	running := filepath.Join(t.TempDir(), "old.db")
	oldDatabase(t, running)
	// As left by a crash: the data is in the log, not yet in the main file.
	path := filepath.Join(t.TempDir(), "traveler.db")
	copyFile(t, running, path)
	copyFile(t, running+"-wal", path+"-wal")

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Places) != 2 || len(snap.Trips) != 2 || snap.Generation != "" {
		t.Fatalf("after the upgrade: %+v", snap)
	}
	one, five := snap.Trips[0], snap.Trips[1]
	if one.ID != 1 || one.Title != "One" || one.Description != "text" || one.UpdatedAt != "f" ||
		!reflect.DeepEqual(one.PlaceIDs, []int64{2, 1}) || five.ID != 5 {
		t.Errorf("trips changed: %+v", snap.Trips)
	}
	if one.Revision == "" || one.Revision == five.Revision {
		t.Errorf("revisions %q and %q", one.Revision, five.Revision)
	}
	if ref := snap.Places[0].Ref(); ref != "place:2" { // Hamlet sorts first
		t.Errorf("the ref of an existing town changed to %q", ref)
	}
	// Existing data can be changed, and new rows continue the numbering.
	if _, err := s.SaveTrip(ctx, one, []travel.Place{{ID: 2}}); err != nil {
		t.Error(err)
	}
	if err := addBoth(s); err != nil {
		t.Error(err)
	}

	// The log is gone, and the main file holds everything.
	if _, err := os.Stat(path + "-wal"); !os.IsNotExist(err) {
		t.Errorf("-wal still there: %v", err)
	}
	copied := filepath.Join(t.TempDir(), "copy.db")
	copyFile(t, path, copied)
	if got := load(t, copied); len(got.Trips) != 3 {
		t.Errorf("the copy has %d trips, want 3", len(got.Trips))
	}
}

// While another program holds the database in WAL mode it cannot be switched.
// Starting anyway would leave the copying trap in place without a word.
func TestOpenFailsWhileWALCannotBeLeft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old := oldDatabase(t, path)
	s, err := Open(context.Background(), path)
	if err == nil {
		s.Close()
		t.Fatal("opened a database that another connection keeps in WAL mode")
	}
	t.Log(err)
	// The other program is unaffected.
	var version int
	if err := old.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Errorf("version %d, %v", version, err)
	}
}
