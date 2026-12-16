package main

// Flat format of /showbanks: amounts and dates as French-formatted text.

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type bankTransaction struct {
	ID           string `json:"id"`
	From         string `json:"from"`
	Category     string `json:"category,omitempty"`
	Amount       string `json:"amount"`
	Date         string `json:"date"`
	Note         string `json:"note,omitempty"`
	Account      string `json:"account,omitempty"`
	Connection   string `json:"connection,omitempty"`
	ChequeNumber string `json:"cheque_number,omitempty"`
	Labels       string `json:"labels,omitempty"`
}

const fetchedAtHeader = "X-Data-Fetched-At"

// operationID is the unique and stable identifier of a transaction.
func operationID(o operation) string {
	sum := sha256.Sum256([]byte(o.account + "\x00" + o.key))
	return hex.EncodeToString(sum[:16])
}

// bankOf removes the currency and number from an account name; bank names may
// hold spaces.
func bankOf(account string) string {
	words := strings.Split(account, " ")
	return strings.Join(words[:max(1, len(words)-2)], " ")
}

// toBankTransaction takes the custom name of the account, empty if it has none.
func toBankTransaction(o operation, label string) bankTransaction {
	date := o.date
	if t, err := time.Parse(time.DateOnly, o.date); err == nil {
		date = t.Format("02/01/2006")
	}
	return bankTransaction{
		ID:         operationID(o),
		From:       o.label,
		Amount:     strings.Replace(strconv.FormatFloat(o.amount, 'f', 2, 64), ".", ",", 1),
		Date:       date,
		Account:    cmp.Or(label, o.account),
		Connection: bankOf(o.account),
	}
}

func (s *server) showbanks(w http.ResponseWriter, r *http.Request) {
	m, err := loadModel(s.db)
	if err != nil {
		s.fail(w, err)
		return
	}
	names, err := aliases(s.db)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := []bankTransaction{}
	for _, o := range m.operations {
		out = append(out, toBankTransaction(o, names[o.account]))
	}
	// Date of the oldest snapshot, so that a failing account shows.
	var oldest time.Time
	for _, b := range m.balances {
		if t, err := time.Parse(time.RFC3339, b.fetched); err == nil && (oldest.IsZero() || t.Before(oldest)) {
			oldest = t
		}
	}
	if !oldest.IsZero() {
		w.Header().Set(fetchedAtHeader, oldest.UTC().Format(time.RFC3339))
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	maxAuthFailures   = 10
	authFailureWindow = time.Minute
)

// authLimiter counts authentication failures per IP over a fixed window.
type authLimiter struct {
	mu       sync.Mutex
	start    time.Time
	failures map[string]int
}

func (l *authLimiter) check(ip string, failed bool) (blocked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.start) >= authFailureWindow {
		l.start, l.failures = time.Now(), map[string]int{}
	}
	if l.failures[ip] >= maxAuthFailures {
		return true
	}
	if failed {
		l.failures[ip]++
	}
	return false
}
