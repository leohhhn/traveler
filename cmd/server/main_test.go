package main

import (
	"strings"
	"testing"
)

func TestDatabasePath(t *testing.T) {
	for url, want := range map[string]string{
		"file:data/traveler.db":         "data/traveler.db",
		"data/traveler.db":              "data/traveler.db",
		"traveler.db":                   "traveler.db",
		"./my:trips.db":                 "./my:trips.db",
		"/var/lib/t.db":                 "/var/lib/t.db",
		"file:/var/lib/t.db":            "/var/lib/t.db",
		"file:///var/lib/t.db":          "/var/lib/t.db",
		"file://localhost/var/lib/t.db": "/var/lib/t.db",
		"FILE:data/t.db":                "data/t.db",
		" file:data/t.db\n":             "data/t.db",
		`C:\trips\t.db`:                 `C:\trips\t.db`,
	} {
		if got, err := databasePath(url); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", url, got, err, want)
		}
	}
}

func TestDatabasePathRejects(t *testing.T) {
	for _, url := range []string{
		"libsql://db.example.turso.io?authToken=secret",
		"https://user:secret@example.com/db",
		"wss://example.com",
		"postgres://user:secret@localhost/trips",
		"sqlite:data/t.db",
		"sqlite3://data/t.db",
		"LibSQL://example.com",
		"file://data/t.db", // "data" would be a host, not a directory
		"file://example.com/t.db",
		"file:libsql://example.com",
		"file:",
		"file://",
		"file:///",
		":memory:",
		"file::memory:",
		"   ",
	} {
		got, err := databasePath(url)
		if err == nil {
			t.Errorf("%q was accepted as the file %q", url, got)
			continue
		}
		// The message names the setting and never repeats a password or token.
		if msg := err.Error(); !strings.Contains(msg, "DATABASE_URL") || strings.Contains(msg, "secret") {
			t.Errorf("%q: unclear or unsafe message %q", url, msg)
		}
	}
}
