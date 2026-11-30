package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const emptyBackup = `{"version":1,"places":[],"trips":[]}`

// importFile imports body and returns where the old data was saved, if it was.
func (a app) importFile(body string) string {
	a.t.Helper()
	var res struct{ Backup string }
	if err := json.Unmarshal([]byte(a.want(200, "POST", "/api/import", body)), &res); err != nil {
		a.t.Fatal(err)
	}
	return res.Backup
}

func snapshotFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "test.db.before-import-*"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestImportSavesSnapshot(t *testing.T) {
	dir := t.TempDir()
	a := newAppAt(t, filepath.Join(dir, "test.db"))
	a.want(200, "POST", "/api/places/mark",
		`{"new":{"name":"<Hamlet> & co","country_code":"RS","lat":44,"lng":20},"visited":false,"wishlist":true}`)
	a.want(201, "POST", "/api/trips", trip("Japan", "2024", kyoto, tokyo, "place:1"))
	before := a.want(200, "GET", "/api/export", "")

	path := a.importFile(emptyBackup)
	if !filepath.IsAbs(path) || filepath.Dir(path) != dir {
		t.Fatalf("backup %q is not an absolute path next to the database in %s", path, dir)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Errorf("the snapshot is readable by others: %v", info.Mode())
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Nothing is lost by importing over empty data, and nothing is saved, so
	// repeating a bad import cannot push the good snapshot out.
	for range 30 {
		if again := a.importFile(emptyBackup); again != "" {
			t.Fatalf("saved empty data to %s", again)
		}
	}
	if files := snapshotFiles(t, dir); !slices.Equal(files, []string{path}) {
		t.Fatalf("snapshots: %v", files)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, "*tmp*")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}

	// The snapshot goes back in through the normal import.
	a.importFile(string(saved))
	if after := a.want(200, "GET", "/api/export", ""); after != before {
		t.Fatalf("restore changed the data:\n%s\n%s", before, after)
	}
}

func TestSnapshotsAreBounded(t *testing.T) {
	dir := t.TempDir()
	a := newAppAt(t, filepath.Join(dir, "test.db"))
	// Files that are not this database's snapshots are never removed.
	others := []string{"other.db.before-import-20000101T000000.000000000Z-AAAAAAAA.json",
		"test.db.before-import-keep-me.json", "notes.json"}
	for _, name := range others {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":false}`)
	data := a.want(200, "GET", "/api/export", "")

	var made []string
	seen := map[string]bool{}
	for range 15 {
		path := a.importFile(data)
		if path == "" || seen[path] {
			t.Fatalf("snapshot name %q is empty or reused", path)
		}
		seen[path] = true
		made = append(made, path)
	}
	kept := snapshotFiles(t, dir)
	kept = slices.DeleteFunc(kept, func(p string) bool { return strings.Contains(p, "keep-me") })
	if !slices.Equal(kept, made[5:]) {
		t.Errorf("kept %d snapshots %v, want the newest 10", len(kept), kept)
	}
	for _, name := range others {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestImportAbortsWithoutSnapshot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	a := newAppAt(t, filepath.Join(dir, "test.db"))
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":false}`)
	before := a.want(200, "GET", "/api/export", "")

	// No new file can be made, though the open database stays writable.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	body := a.want(500, "POST", "/api/import", emptyBackup)
	if !strings.Contains(body, "nothing was imported") {
		t.Error("unclear message: " + body)
	}
	if after := a.want(200, "GET", "/api/export", ""); after != before {
		t.Fatalf("the import went ahead:\n%s", after)
	}
}

func TestRejectedImportSavesNothing(t *testing.T) {
	dir := t.TempDir()
	a := newAppAt(t, filepath.Join(dir, "test.db"))
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":false}`)
	a.want(400, "POST", "/api/import", `{"version":1}`)
	if files := snapshotFiles(t, dir); len(files) != 0 {
		t.Errorf("snapshots: %v", files)
	}
}
