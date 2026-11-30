package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leohhhn/traveler/internal/travel"
)

func snapshotsOf(t *testing.T, s *Store) []string {
	t.Helper()
	files, err := filepath.Glob(s.path + snapshotInfix + "*")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A request reads a place and writes it in separate transactions, so the write
// must notice an import that happened in between.
func TestWritesRejectPlacesFromBeforeAnImport(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	town := travel.Place{Kind: travel.KindCity, CountryCode: "RS", Name: "Town", Lat: 44, Lng: 20}
	if _, err := s.Mark(ctx, town, true, false); err != nil {
		t.Fatal(err)
	}
	before, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old := before.Places[0]
	if _, err := s.Replace(ctx, before); err != nil { // the same ids again
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, old, false, false); !errors.Is(err, ErrStale) {
		t.Errorf("Mark: %v", err)
	}
	trip := travel.Trip{Title: "x", StartDate: "2024"}
	if _, err := s.SaveTrip(ctx, trip, []travel.Place{old}); !errors.Is(err, ErrStale) {
		t.Errorf("SaveTrip: %v", err)
	}
	after, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Places) != 1 || !after.Places[0].MarkedVisited || len(after.Trips) != 0 {
		t.Errorf("stale writes changed the data: %+v", after)
	}
}

func TestFailedReplaceLeavesNoSnapshot(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, err := s.Mark(ctx, italy, true, false); err != nil {
		t.Fatal(err)
	}
	twice := italy
	twice.ID = 1
	again := italy
	again.ID = 2
	// The database refuses the same country twice, after the copy was written.
	saved, err := s.Replace(ctx, travel.Snapshot{Places: []travel.Place{twice, again}})
	if err == nil || errors.Is(err, ErrBackup) || saved != "" {
		t.Fatalf("saved %q, error %v", saved, err)
	}
	if files := snapshotsOf(t, s); len(files) != 0 {
		t.Errorf("snapshots left: %v", files)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Places) != 1 || !snap.Places[0].MarkedVisited {
		t.Errorf("data changed: %+v", snap.Places)
	}
}

// A copy too large to import would be no backup.
func TestReplaceRefusesUnrestorableSnapshot(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	place := italy
	place.ID = 1
	big := travel.Snapshot{Places: []travel.Place{place}}
	long := strings.Repeat("é", 10_000)
	for id := int64(1); len(long)*int(id-1) <= travel.MaxBackupBytes; id++ {
		big.Trips = append(big.Trips, travel.Trip{ID: id, Title: "x", StartDate: "2024", Description: long,
			PlaceIDs: []int64{1}})
	}
	if _, err := s.Replace(ctx, big); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(ctx, travel.Snapshot{}); !errors.Is(err, ErrBackup) {
		t.Fatalf("error %v", err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Trips) != len(big.Trips) || len(snapshotsOf(t, s)) != 0 {
		t.Errorf("%d trips left, snapshots %v", len(snap.Trips), snapshotsOf(t, s))
	}
}

// Every change that succeeds must end up in a snapshot or in the current data,
// even when made while an import runs. The writer has its own connection, so
// only the database's locking orders the two.
func TestNoWriteIsLostDuringReplace(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	other, err := Open(ctx, s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := s.Mark(ctx, italy, true, false); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wrote := make(chan struct{}, 1) // signalled after writes
	var written []string
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// A writer that never pauses could keep the lock from the imports.
			time.Sleep(time.Millisecond)
			town := travel.Place{Kind: travel.KindCity, CountryCode: "RS", Name: fmt.Sprintf("Town %d", i)}
			if _, err := other.Mark(ctx, town, true, false); err != nil {
				t.Errorf("write %d: %v", i, err)
				close(wrote) // do not leave the imports waiting
				return
			}
			written = append(written, town.Name)
			select {
			case wrote <- struct{}{}:
			default:
			}
		}
	}()

	base := italy
	base.ID, base.Wishlist = 1, true
	var files []string
	for range keptSnapshots {
		<-wrote // writes are under way
		saved, err := s.Replace(ctx, travel.Snapshot{Places: []travel.Place{base}})
		if err != nil {
			t.Error(err)
			break
		}
		files = append(files, saved)
	}
	close(stop)
	wg.Wait()

	current, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, p := range current.Places {
		found[p.Name] = true
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var backup travel.Backup
		if err := json.Unmarshal(b, &backup); err != nil {
			t.Fatal(err)
		}
		for _, p := range backup.Places {
			found[p.Name] = true
		}
	}
	for _, name := range written {
		if !found[name] {
			t.Errorf("%s was lost (%d writes)", name, len(written))
		}
	}
	t.Logf("%d concurrent writes", len(written))
}
