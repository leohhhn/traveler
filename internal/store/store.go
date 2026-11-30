// Package store keeps places and trips in SQLite.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/leohhhn/traveler/internal/travel"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound is returned when a trip or place does not exist.
var ErrNotFound = errors.New("not found")

// ErrStale is returned for a change based on data that has since been changed or
// replaced.
var ErrStale = errors.New("out of date")

// Store is the database.
type Store struct {
	db   *sql.DB
	path string // absolute path of the database file
	now  func() time.Time
}

// Open opens or creates the database file and brings its schema up to date.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("unusable database path %q", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Create the file first so that it is private to the user.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	// The rollback journal, not WAL: every change is in the database file itself
	// once saved, so a copy of that one file has all the data. WAL's concurrent
	// reading would not be used with a single connection.
	db, err := sql.Open("sqlite", path+
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// One connection keeps writes simple; this is a single-user app.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: abs, now: time.Now}
	if err := checkJournal(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s (is another program using it?): %w", path, err)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// checkJournal makes sure a database from an earlier version has left WAL mode,
// which SQLite only allows while nothing else has it open.
func checkJournal(ctx context.Context, db *sql.DB) error {
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("the journal mode is still %q", mode)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrate applies the numbered SQL files that have not run yet. The number of
// applied files is kept in SQLite's user_version.
func (s *Store) migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations, "migrations/*.sql") // sorted
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > len(names) {
			return fmt.Errorf("the database is newer than this program (version %d)", version)
		}
		for _, name := range names[version:] {
			b, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(b)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(names)))
		return err
	})
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) timestamp() string { return s.now().UTC().Format(time.RFC3339) }

// Snapshot reads all places and trips.
func (s *Store) Snapshot(ctx context.Context) (travel.Snapshot, error) {
	var snap travel.Snapshot
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		snap, err = snapshot(ctx, tx)
		return err
	})
	return snap, err
}

func snapshot(ctx context.Context, tx *sql.Tx) (travel.Snapshot, error) {
	snap := travel.Snapshot{Places: []travel.Place{}, Trips: []travel.Trip{}}
	var err error
	if snap.Generation, err = generation(ctx, tx); err != nil {
		return snap, err
	}
	err = each(ctx, tx, `SELECT id, kind, country_code, COALESCE(geonames_id, 0), name, lat, lng,
		marked_visited, wishlist, created_at, updated_at FROM places ORDER BY name, id`,
		func(r *sql.Rows) error {
			p := travel.Place{Generation: snap.Generation}
			err := r.Scan(&p.ID, &p.Kind, &p.CountryCode, &p.GeonamesID, &p.Name, &p.Lat, &p.Lng,
				&p.MarkedVisited, &p.Wishlist, &p.CreatedAt, &p.UpdatedAt)
			snap.Places = append(snap.Places, p)
			return err
		})
	if err != nil {
		return snap, err
	}
	index := map[int64]int{}
	err = each(ctx, tx, `SELECT id, title, start_date, end_date, description, created_at, updated_at, revision
		FROM trips ORDER BY id`,
		func(r *sql.Rows) error {
			var t travel.Trip
			err := r.Scan(&t.ID, &t.Title, &t.StartDate, &t.EndDate, &t.Description, &t.CreatedAt, &t.UpdatedAt,
				&t.Revision)
			index[t.ID] = len(snap.Trips)
			snap.Trips = append(snap.Trips, t)
			return err
		})
	if err != nil {
		return snap, err
	}
	err = each(ctx, tx, `SELECT trip_id, place_id FROM trip_places ORDER BY trip_id, position`,
		func(r *sql.Rows) error {
			var trip, place int64
			if err := r.Scan(&trip, &place); err != nil {
				return err
			}
			i := index[trip]
			snap.Trips[i].PlaceIDs = append(snap.Trips[i].PlaceIDs, place)
			return nil
		})
	return snap, err
}

// newToken returns a random value for a revision or generation.
func newToken() string { return rand.Text()[:16] }

func generation(ctx context.Context, tx *sql.Tx) (token string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT token FROM data_generation WHERE id = 1`).Scan(&token)
	return token, err
}

// checkRevision verifies that a change to a trip is based on its stored state.
// It must run in the transaction that makes the change.
func checkRevision(ctx context.Context, tx *sql.Tx, id int64, revision string) error {
	var current string
	err := tx.QueryRowContext(ctx, `SELECT revision FROM trips WHERE id = ?`, id).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows) && revision == "":
		return ErrNotFound
	case errors.Is(err, sql.ErrNoRows):
		return ErrStale
	case err != nil:
		return err
	case revision == "":
		return travel.Invalidf("the trip's revision is missing, so newer changes cannot be protected")
	case revision != current:
		return ErrStale
	}
	return nil
}

func each(ctx context.Context, tx *sql.Tx, query string, fn func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ensure returns the id of the stored place matching p, creating it if needed.
// A non-zero p.ID must refer to an existing place of the current generation.
func (s *Store) ensure(ctx context.Context, tx *sql.Tx, p travel.Place) (int64, error) {
	var id int64
	var err error
	switch {
	case p.ID != 0:
		current, err := generation(ctx, tx)
		if err != nil {
			return 0, err
		}
		if p.Generation != current {
			return 0, ErrStale
		}
		err = tx.QueryRowContext(ctx, `SELECT id FROM places WHERE id = ?`, p.ID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return id, err
	case p.Kind == travel.KindCountry:
		err = tx.QueryRowContext(ctx,
			`SELECT id FROM places WHERE kind = 'country' AND country_code = ?`, p.CountryCode).Scan(&id)
	case p.GeonamesID != 0:
		err = tx.QueryRowContext(ctx, `SELECT id FROM places WHERE geonames_id = ?`, p.GeonamesID).Scan(&id)
	default: // a new hand-added town
		err = sql.ErrNoRows
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx, `INSERT INTO places
		(kind, country_code, geonames_id, name, lat, lng, created_at, updated_at)
		VALUES (?, ?, NULLIF(?, 0), ?, ?, ?, ?, ?)`,
		p.Kind, p.CountryCode, p.GeonamesID, p.Name, p.Lat, p.Lng, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// prune removes places that carry no information: no mark and no trip.
func prune(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM places WHERE marked_visited = 0 AND wishlist = 0
		AND NOT EXISTS (SELECT 1 FROM trip_places WHERE place_id = places.id)`)
	return err
}

// Mark sets the hand marks of a place. It returns the place with its id, which
// no longer exists if both marks are off and no trip uses it.
func (s *Store) Mark(ctx context.Context, p travel.Place, visited, wishlist bool) (travel.Place, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		id, err := s.ensure(ctx, tx, p)
		if err != nil {
			return err
		}
		p.ID = id
		if p.Generation, err = generation(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE places SET marked_visited = ?, wishlist = ?, updated_at = ? WHERE id = ?`,
			visited, wishlist, s.timestamp(), id); err != nil {
			return err
		}
		return prune(ctx, tx)
	})
	return p, err
}

// SaveTrip creates the trip when t.ID is zero and replaces it otherwise, which
// requires t.Revision to be the stored one. It returns the trip with its id and
// new revision.
func (s *Store) SaveTrip(ctx context.Context, t travel.Trip, places []travel.Place) (travel.Trip, error) {
	if err := t.Validate(len(places)); err != nil {
		return travel.Trip{}, err
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		if t.ID == 0 {
			t.Revision = newToken()
			res, err := tx.ExecContext(ctx, `INSERT INTO trips
				(title, start_date, end_date, description, created_at, updated_at, revision)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				t.Title, t.StartDate, t.EndDate, t.Description, now, now, t.Revision)
			if err != nil {
				return err
			}
			if t.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		} else {
			if err := checkRevision(ctx, tx, t.ID, t.Revision); err != nil {
				return err
			}
			t.Revision = newToken()
			res, err := tx.ExecContext(ctx, `UPDATE trips SET title = ?, start_date = ?, end_date = ?,
				description = ?, updated_at = ?, revision = ? WHERE id = ?`,
				t.Title, t.StartDate, t.EndDate, t.Description, now, t.Revision, t.ID)
			if err := affectedOne(res, err); err != nil {
				return err
			}
		}
		// Resolve places before unlinking the old ones.
		ids := make([]int64, 0, len(places))
		seen := map[int64]bool{}
		for _, p := range places {
			id, err := s.ensure(ctx, tx, p)
			if err != nil {
				return err
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM trip_places WHERE trip_id = ?`, t.ID); err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO trip_places (trip_id, place_id, position) VALUES (?, ?, ?)`, t.ID, id, i); err != nil {
				return err
			}
		}
		return prune(ctx, tx)
	})
	if err != nil {
		return travel.Trip{}, err
	}
	return t, nil
}

// DeleteTrip removes a trip, given its current revision. Hand marks are not
// affected.
func (s *Store) DeleteTrip(ctx context.Context, id int64, revision string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkRevision(ctx, tx, id, revision); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM trips WHERE id = ?`, id)
		if err := affectedOne(res, err); err != nil {
			return err
		}
		return prune(ctx, tx)
	})
}

func affectedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	return err
}

// Replace swaps all data for the snapshot, keeping its ids and timestamps. The
// snapshot must already be validated; constraint violations abort the change.
//
// The data being replaced is first saved to a file, whose path is returned; it
// is empty if there was no data. If the file cannot be written, nothing changes
// and the error wraps ErrBackup.
func (s *Store) Replace(ctx context.Context, snap travel.Snapshot) (saved string, err error) {
	// One write transaction covers both steps, so no change can fall between
	// the saved copy and the replacement.
	err = s.tx(ctx, func(tx *sql.Tx) error {
		old, err := snapshot(ctx, tx)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrBackup, err)
		}
		if len(old.Places) > 0 || len(old.Trips) > 0 {
			if saved, err = s.saveSnapshot(old); err != nil {
				return fmt.Errorf("%w: %w", ErrBackup, err)
			}
		}
		if err := replace(ctx, tx, snap); err != nil {
			// Nothing will change, so the copy is not needed. Keeping it would
			// let repeated failures pile up.
			if saved != "" {
				os.Remove(saved) //nolint:errcheck // a spare copy does no harm
			}
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if saved != "" {
		s.pruneSnapshots(saved)
	}
	return saved, nil
}

func replace(ctx context.Context, tx *sql.Tx, snap travel.Snapshot) error {
	for _, q := range []string{`DELETE FROM trip_places`, `DELETE FROM trips`, `DELETE FROM places`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	// Reset id counters that an earlier import pushed out of range. Others
	// are kept, so ids are not handed out again.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sqlite_sequence
		WHERE name IN ('places', 'trips') AND seq > ?`, int64(travel.MaxID)); err != nil {
		return err
	}
	for _, p := range snap.Places {
		if _, err := tx.ExecContext(ctx, `INSERT INTO places (id, kind, country_code, geonames_id, name,
			lat, lng, marked_visited, wishlist, created_at, updated_at)
			VALUES (?, ?, ?, NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Kind, p.CountryCode, p.GeonamesID, p.Name, p.Lat, p.Lng,
			p.MarkedVisited, p.Wishlist, p.CreatedAt, p.UpdatedAt); err != nil {
			return fmt.Errorf("place %d: %w", p.ID, err)
		}
	}
	for _, t := range snap.Trips {
		if _, err := tx.ExecContext(ctx, `INSERT INTO trips (id, title, start_date, end_date, description,
			created_at, updated_at, revision) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Title, t.StartDate, t.EndDate, t.Description, t.CreatedAt, t.UpdatedAt,
			newToken()); err != nil {
			return fmt.Errorf("trip %d: %w", t.ID, err)
		}
		for i, id := range t.PlaceIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO trip_places (trip_id, place_id, position) VALUES (?, ?, ?)`, t.ID, id, i); err != nil {
				return fmt.Errorf("trip %d: %w", t.ID, err)
			}
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE data_generation SET token = ? WHERE id = 1`, newToken())
	return err
}
