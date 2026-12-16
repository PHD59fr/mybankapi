// Account management from the web UI: link, rename and remove.

package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

type managedAccount struct {
	Account    string     `json:"account"`
	Label      string     `json:"label"`
	Bank       string     `json:"bank"`
	Linked     bool       `json:"linked"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
}

// aliases returns the custom names given to accounts.
func aliases(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query("SELECT account, label FROM aliases")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var account, label string
		if err := rows.Scan(&account, &label); err != nil {
			return nil, err
		}
		out[account] = label
	}
	return out, rows.Err()
}

// managedAccounts lists the linked accounts and those which only have history.
func (s *server) managedAccounts() ([]managedAccount, error) {
	sessions, err := loadSessions()
	if err != nil {
		return nil, err
	}
	m, err := loadModel(s.db)
	if err != nil {
		return nil, err
	}
	names, err := aliases(s.db)
	if err != nil {
		return nil, err
	}
	found := map[string]managedAccount{}
	for _, b := range m.balances {
		bank, _, _ := strings.Cut(b.account, " ")
		found[b.account] = managedAccount{Account: b.account, Bank: bank}
	}
	for bankName, session := range sessions {
		for _, acc := range session.Accounts {
			name := accountName(bankName, acc)
			found[name] = managedAccount{Account: name, Bank: bankName, Linked: true, ValidUntil: &session.ValidUntil}
		}
	}
	out := []managedAccount{}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		a := found[name]
		a.Label = names[name]
		out = append(out, a)
	}
	return out, nil
}

func (s *server) listManaged(w http.ResponseWriter, r *http.Request) {
	out, err := s.managedAccounts()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(v); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid request"})
		return false
	}
	return true
}

// report sends errors of the bank side to the user, who needs them to act.
func report(w http.ResponseWriter, code int, err error) {
	log.Print(err)
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// rename sets the custom name of an account; an empty one restores the default.
func (s *server) rename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Account, Label string }
	if !readJSON(w, r, &in) {
		return
	}
	label := strings.TrimSpace(clean(in.Label))
	if in.Account == "" || len([]rune(label)) > 40 {
		writeJSON(w, 400, map[string]string{"error": "an account and a name of 40 characters at most are required"})
		return
	}
	var err error
	if label == "" {
		_, err = s.db.Exec("DELETE FROM aliases WHERE account=?", in.Account)
	} else {
		_, err = s.db.Exec("INSERT OR REPLACE INTO aliases VALUES(?,?)", in.Account, label)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// remove unlinks an account, and deletes its history only when asked to.
func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Account string
		History bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	// A running sync would write the history back.
	if !s.sync.TryLock() {
		writeJSON(w, 409, map[string]string{"error": "a sync is running, try again later"})
		return
	}
	defer s.sync.Unlock()
	s.config.Lock()
	defer s.config.Unlock()
	if err := removeAccount(s.db, in.Account, in.History); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func removeAccount(db *sql.DB, name string, history bool) error {
	sessions, err := loadSessions()
	if err != nil {
		return err
	}
	for bankName, session := range sessions {
		session.Accounts = slices.DeleteFunc(session.Accounts, func(a account) bool {
			return accountName(bankName, a) == name
		})
		if len(session.Accounts) == 0 {
			delete(sessions, bankName)
		} else {
			sessions[bankName] = session
		}
	}
	if err := saveSessions(sessions); err != nil || !history {
		return err
	}
	for _, query := range []string{
		"DELETE FROM operations WHERE account=?",
		"DELETE FROM balances WHERE account=?",
		"DELETE FROM aliases WHERE account=?",
	} {
		if _, err := db.Exec(query, name); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) listBanks(w http.ResponseWriter, r *http.Request) {
	country := strings.ToUpper(r.URL.Query().Get("country"))
	if len(country) != 2 {
		writeJSON(w, 400, map[string]string{"error": "a two-letter country code is required"})
		return
	}
	list, err := banks(country)
	if err != nil {
		report(w, 502, err)
		return
	}
	names := []string{}
	for _, b := range list {
		names = append(names, b.Name)
	}
	slices.Sort(names)
	writeJSON(w, 200, names)
}

func (s *server) linkStart(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Country string }
	if !readJSON(w, r, &in) {
		return
	}
	pending, err := startLink(in.Name, strings.ToUpper(in.Country))
	if err != nil {
		report(w, 502, err)
		return
	}
	s.config.Lock()
	s.pending = &pending
	s.config.Unlock()
	writeJSON(w, 200, map[string]string{"url": pending.URL})
}

func (s *server) linkFinish(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address string }
	if !readJSON(w, r, &in) {
		return
	}
	s.config.Lock()
	defer s.config.Unlock()
	if s.pending == nil {
		writeJSON(w, 409, map[string]string{"error": "no authorization in progress, start again"})
		return
	}
	count, err := finishLink(*s.pending, in.Address)
	if err != nil {
		report(w, 502, err)
		return
	}
	s.pending = nil
	writeJSON(w, 200, map[string]int{"accounts": count})
}
