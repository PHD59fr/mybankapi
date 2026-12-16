// API keys, stored hashed in the database.

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type apiKey struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Created string `json:"created"`
	Current bool   `json:"current"`
}

// keyContext carries the id of the key of a request.
type keyContext struct{}

// Keys are long random values: a plain hash is enough, no slow one is needed.
func hashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func newKey() (string, error) {
	random := make([]byte, 32)
	_, err := rand.Read(random)
	return hex.EncodeToString(random), err
}

func addKey(db *sql.DB, name, key string) error {
	_, err := db.Exec("INSERT INTO api_keys(name, hash, created) VALUES(?,?,?)",
		name, hashKey(key), time.Now().UTC().Format(time.RFC3339))
	return err
}

// findKey returns the id of a key, or sql.ErrNoRows if it is unknown.
func findKey(db *sql.DB, key string) (id int64, err error) {
	err = db.QueryRow("SELECT id FROM api_keys WHERE hash=?", hashKey(key)).Scan(&id)
	return id, err
}

// initKeys imports the first key from the environment. Later starts ignore it,
// so that a key changed or deleted in the web UI stays so.
func initKeys(db *sql.DB, initial string) error {
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM api_keys").Scan(&count); err != nil || count > 0 {
		return err
	}
	if initial == "" {
		return errors.New("no API key yet: set API_KEY for the first start")
	}
	return addKey(db, "default", initial)
}

// cmdKey creates a key from the command line, to get back in if all are lost.
func cmdKey(name string) error {
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	key, err := newKey()
	if err != nil {
		return err
	}
	if err := addKey(db, name, key); err != nil {
		return err
	}
	fmt.Println(key)
	return nil
}

func (s *server) listKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query("SELECT id, name, created FROM api_keys ORDER BY id")
	if err != nil {
		s.fail(w, err)
		return
	}
	defer func() { _ = rows.Close() }()
	current, _ := r.Context().Value(keyContext{}).(int64)
	out := []apiKey{}
	for rows.Next() {
		var k apiKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Created); err != nil {
			s.fail(w, err)
			return
		}
		k.Current = k.ID == current
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

// createKey returns the new key: it cannot be read again later.
func (s *server) createKey(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !readJSON(w, r, &in) {
		return
	}
	name := strings.TrimSpace(clean(in.Name))
	if name == "" || len([]rune(name)) > 40 {
		writeJSON(w, 400, map[string]string{"error": "a name of 40 characters at most is required"})
		return
	}
	key, err := newKey()
	if err == nil {
		err = addKey(s.db, name, key)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"key": key})
}

// changed answers 404 or 409 when a statement on a key did nothing.
func (s *server) changed(w http.ResponseWriter, result sql.Result, err error, code int, message string, ok any) {
	var count int64
	if err == nil {
		count, err = result.RowsAffected()
	}
	switch {
	case err != nil:
		s.fail(w, err)
	case count == 0:
		writeJSON(w, code, map[string]string{"error": message})
	default:
		writeJSON(w, 200, ok)
	}
}

// regenerateKey replaces the value of a key; the old one stops working.
func (s *server) regenerateKey(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID int64 }
	if !readJSON(w, r, &in) {
		return
	}
	key, err := newKey()
	if err != nil {
		s.fail(w, err)
		return
	}
	result, err := s.db.Exec("UPDATE api_keys SET hash=? WHERE id=?", hashKey(key), in.ID)
	s.changed(w, result, err, 404, "unknown key", map[string]string{"key": key})
}

func (s *server) deleteKey(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID int64 }
	if !readJSON(w, r, &in) {
		return
	}
	// The last key stays, or nobody could get in.
	result, err := s.db.Exec("DELETE FROM api_keys WHERE id=? AND (SELECT COUNT(*) FROM api_keys)>1", in.ID)
	s.changed(w, result, err, 409, "the last key cannot be deleted", map[string]string{"status": "ok"})
}

func withKey(r *http.Request, id int64) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), keyContext{}, id))
}
