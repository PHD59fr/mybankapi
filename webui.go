// The web UI can be turned off, leaving only the data API.

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const webOffMessage = "the web UI is off, turn it on with: mybankapi web on"

// getSetting returns an empty string for a setting never saved.
func getSetting(db *sql.DB, name string) (string, error) {
	var value string
	err := db.QueryRow("SELECT value FROM settings WHERE name=?", name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func setSetting(db *sql.DB, name, value string) error {
	_, err := db.Exec("INSERT OR REPLACE INTO settings VALUES(?,?)", name, value)
	return err
}

func webEnabled(db *sql.DB) (bool, error) {
	value, err := getSetting(db, "web")
	return value != "off", err
}

// cmdWeb applies at once, also to a running server.
func cmdWeb(state string) error {
	if state != "on" && state != "off" {
		return errUsage
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := setSetting(db, "web", state); err != nil {
		return err
	}
	fmt.Println("web UI", state)
	return nil
}

// webOnly hides the page and its management routes while the web UI is off.
func (s *server) webOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/api/settings/") {
			enabled, err := webEnabled(s.db)
			if err != nil {
				s.fail(w, err)
				return
			}
			if !enabled {
				writeJSON(w, 404, map[string]string{"error": webOffMessage})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// webOff turns the web UI off. Only the command line turns it on again.
func (s *server) webOff(w http.ResponseWriter, r *http.Request) {
	if err := setSetting(s.db, "web", "off"); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
