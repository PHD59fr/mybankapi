// Automatic sync, set in the web UI or with MYBANKAPI_SYNC_INTERVAL.

package main

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"time"
)

// minSyncInterval is the shortest choice. Banks often allow only 4 background
// accesses a day, so short intervals may get syncs refused.
const minSyncInterval = time.Minute

var errInterval = errors.New("the sync interval must be a duration of at least 1m, or off")

// parseInterval returns 0 when automatic sync is off.
func parseInterval(v string) (time.Duration, error) {
	if v == "" || v == "off" {
		return 0, nil
	}
	interval, err := time.ParseDuration(v)
	if err != nil || interval < minSyncInterval {
		return 0, errInterval
	}
	return interval, nil
}

// syncInterval prefers the choice made in the web UI to the environment.
func syncInterval(db *sql.DB) (time.Duration, error) {
	value, err := getSetting(db, "sync_interval")
	if err != nil {
		return 0, err
	}
	if value == "" {
		value = os.Getenv("MYBANKAPI_SYNC_INTERVAL")
	}
	return parseInterval(value)
}

// syncDue tells whether the last sync, stored so that restarts do not add bank
// accesses, is older than the interval.
func syncDue(db *sql.DB, now time.Time) (bool, error) {
	interval, err := syncInterval(db)
	if err != nil || interval == 0 {
		return false, err
	}
	value, err := getSetting(db, "synced_at")
	if err != nil {
		return false, err
	}
	last, err := time.Parse(time.RFC3339, value)
	return err != nil || now.Sub(last) >= interval, nil
}

// autoSync checks often, so that a new setting applies without restart.
func (s *server) autoSync() {
	for now := range time.Tick(10 * time.Second) {
		due, err := syncDue(s.db, now)
		if due {
			err = s.runSync(nil)
		}
		if err != nil {
			log.Print(err)
		}
	}
}

func (s *server) getSchedule(w http.ResponseWriter, r *http.Request) {
	interval, err := syncInterval(s.db)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]int{"minutes": int(interval.Minutes())})
}

func (s *server) setSchedule(w http.ResponseWriter, r *http.Request) {
	var in struct{ Interval string }
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := parseInterval(in.Interval); err != nil || in.Interval == "" {
		writeJSON(w, 400, map[string]string{"error": errInterval.Error()})
		return
	}
	if err := setSetting(s.db, "sync_interval", in.Interval); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
