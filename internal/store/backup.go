package store

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/leohhhn/traveler/internal/travel"
)

// ErrBackup is returned when an import is abandoned because the data it would
// replace could not be saved first.
var ErrBackup = errors.New("could not save a copy of the current data")

// keptSnapshots is how many pre-import snapshots stay next to the database.
const keptSnapshots = 10

const (
	snapshotInfix = ".before-import-"
	snapshotTime  = "20060102T150405.000000000Z" // fixed width, so names sort by time
)

// saveSnapshot writes snap next to the database as a backup file that can be
// imported, readable only by the user, and returns its path. The file is on disk
// when it returns.
func (s *Store) saveSnapshot(snap travel.Snapshot) (path string, err error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keeps the file within the import limit
	if err := enc.Encode(travel.Backup{Version: travel.BackupVersion, Snapshot: snap}); err != nil {
		return "", err
	}
	if buf.Len() > travel.MaxBackupBytes {
		return "", fmt.Errorf("the copy would be %d bytes, over the import limit of %d", buf.Len(), travel.MaxBackupBytes)
	}

	// Write under a temporary name, so a snapshot is never seen half written.
	dir := filepath.Dir(s.path)
	f, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*") // mode 0600
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			f.Close()           //nolint:errcheck // the first error matters
			os.Remove(f.Name()) //nolint:errcheck // gone already after a rename
		}
	}()
	if _, err := f.Write(buf.Bytes()); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// The random part keeps names unique even if the clock repeats itself.
	path = s.path + snapshotInfix + s.now().UTC().Format(snapshotTime) + "-" + rand.Text()[:8] + ".json"
	if err := os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	if err := syncDir(dir); err != nil {
		os.Remove(path) //nolint:errcheck // the first error matters
		return "", err
	}
	return path, nil
}

// syncDir makes a rename in dir durable. Windows cannot sync a directory.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// pruneSnapshots removes all but the newest snapshots of this database. latest
// is always kept, even if the clock has gone backwards. Failures are logged: the
// import they follow has already happened.
func (s *Store) pruneSnapshots(latest string) {
	dir := filepath.Dir(s.path)
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		slog.Warn("could not remove old snapshots", "error", err)
		return
	}
	name := regexp.MustCompile(`^` + regexp.QuoteMeta(filepath.Base(s.path)+snapshotInfix) +
		`\d{8}T\d{6}\.\d{9}Z-[A-Z2-7]{8}\.json$`)
	var old []string
	for _, e := range entries {
		if name.MatchString(e.Name()) && e.Name() != filepath.Base(latest) {
			old = append(old, e.Name())
		}
	}
	for _, n := range old[:max(0, len(old)-(keptSnapshots-1))] {
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			slog.Warn("could not remove an old snapshot", "error", err)
		}
	}
}
