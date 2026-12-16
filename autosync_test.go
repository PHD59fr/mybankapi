package main

import (
	"testing"
	"time"
)

func TestSyncDue(t *testing.T) {
	t.Setenv("MYBANKAPI_DATA", t.TempDir())
	t.Setenv("MYBANKAPI_SYNC_INTERVAL", "")
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	due := func(want bool) {
		t.Helper()
		if got, err := syncDue(db, now); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	due(false)
	t.Setenv("MYBANKAPI_SYNC_INTERVAL", "8h")
	due(true)
	if err := setSetting(db, "synced_at", now.Add(-7*time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	due(false)
	// The web UI choice wins over the environment.
	if err := setSetting(db, "sync_interval", "6h"); err != nil {
		t.Fatal(err)
	}
	due(true)
	if err := setSetting(db, "sync_interval", "off"); err != nil {
		t.Fatal(err)
	}
	due(false)
	if _, err := parseInterval("30s"); err == nil {
		t.Fatal("an interval under 1m must be refused")
	}
}
