package main

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
)

//go:embed web/index.html
var indexHTML []byte

type apiAccount struct {
	Name     string  `json:"name"`
	Label    string  `json:"label"`
	Balance  float64 `json:"balance"`
	Currency string  `json:"currency"`
	Fetched  string  `json:"fetched"`
}

type apiOperation struct {
	ID       string  `json:"id"`
	Account  string  `json:"account"`
	Date     string  `json:"date"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Label    string  `json:"label"`
	Status   string  `json:"status"`
}

type server struct {
	db   *sql.DB
	sync sync.Mutex
	// config guards sessions.json and the pending authorization.
	config  sync.Mutex
	pending *pendingLink
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// filter applies account, q, from and to to the stored transactions.
func (s *server) filter(r *http.Request) (model, []operation, error) {
	m, err := loadModel(s.db)
	if err != nil {
		return m, nil, err
	}
	q := r.URL.Query()
	account, needle, from, to := q.Get("account"), strings.ToLower(q.Get("q")), q.Get("from"), q.Get("to")
	out := []operation{}
	for _, o := range m.operations {
		if (account == "" || o.account == account) &&
			(from == "" || o.date >= from) && (to == "" || o.date <= to) &&
			strings.Contains(strings.ToLower(o.date+" "+o.label), needle) {
			out = append(out, o)
		}
	}
	return m, out, nil
}

func (s *server) accounts(w http.ResponseWriter, r *http.Request) {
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
	out := []apiAccount{}
	for _, b := range m.balances {
		out = append(out, apiAccount{b.account, names[b.account], b.amount, b.currency, b.fetched})
	}
	writeJSON(w, 200, out)
}

func (s *server) operations(w http.ResponseWriter, r *http.Request) {
	_, ops, err := s.filter(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	limit, offset := 100, 0
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil {
		limit = min(max(v, 1), 10000)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil {
		offset = max(v, 0)
	}
	items := []apiOperation{}
	for _, o := range ops[min(offset, len(ops)):min(offset+limit, len(ops))] {
		items = append(items, apiOperation{operationID(o), o.account, o.date, o.amount, o.currency, o.label, o.status})
	}
	writeJSON(w, 200, map[string]any{"total": len(ops), "items": items})
}

func (s *server) monthly(w http.ResponseWriter, r *http.Request) {
	_, ops, err := s.filter(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, monthlyTotals(ops))
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	sessions, err := loadSessions()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]time.Time{}
	for name, session := range sessions {
		out[name] = session.ValidUntil
	}
	writeJSON(w, 200, map[string]any{"valid_until": out})
}

func (s *server) runSync(psu http.Header) error {
	if !s.sync.TryLock() {
		return errors.New("a sync is already running")
	}
	defer s.sync.Unlock()
	start := time.Now()
	log.Printf("sync started (user present: %t)", psu != nil)
	err := cmdSync(false, psu)
	result := "done"
	if err != nil {
		result = "failed" // the caller logs the error
	}
	log.Printf("sync %s in %s", result, time.Since(start).Round(time.Millisecond))
	return err
}

// psuHeaders describes the browser of the user who asked for a sync. Scripts
// get none: banks expect these headers only when the user is present.
func psuHeaders(r *http.Request) http.Header {
	if !strings.HasPrefix(r.UserAgent(), "Mozilla/") {
		return nil
	}
	// Behind a reverse proxy, the browser's address is in X-Forwarded-For.
	ip, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
	if ip = strings.TrimSpace(ip); net.ParseIP(ip) == nil {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	psu := http.Header{}
	for name, value := range map[string]string{
		"Psu-Ip-Address":      ip,
		"Psu-User-Agent":      r.UserAgent(),
		"Psu-Referer":         r.Referer(),
		"Psu-Accept":          r.Header.Get("Accept"),
		"Psu-Accept-Encoding": r.Header.Get("Accept-Encoding"),
		"Psu-Accept-Language": r.Header.Get("Accept-Language"),
	} {
		if value != "" {
			psu.Set(name, value)
		}
	}
	return psu
}

func (s *server) syncNow(w http.ResponseWriter, r *http.Request) {
	if err := s.runSync(psuHeaders(r)); err != nil {
		log.Print(err)
		writeJSON(w, 502, map[string]string{"error": err.Error() + " (see logs)"})
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) fail(w http.ResponseWriter, err error) {
	log.Print(err)
	writeJSON(w, 500, map[string]string{"error": "internal error (see logs)"})
}

// auth accepts X-Api-Key, Bearer, or Basic with the key as password.
func (s *server) auth(next http.Handler) http.Handler {
	limiter := &authLimiter{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Api-Key")
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); got == "" && ok {
			got = bearer
		}
		if _, password, ok := r.BasicAuth(); got == "" && ok {
			got = password
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		id, err := findKey(s.db, got)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.fail(w, err)
			return
		}
		valid := err == nil
		// A request without a key (first browser visit) does not count.
		if limiter.check(ip, !valid && got != "") {
			w.Header().Set("Retry-After", strconv.Itoa(int(authFailureWindow.Seconds())))
			writeJSON(w, 429, map[string]string{"error": "too many failed attempts"})
			return
		}
		if !valid {
			w.Header().Set("WWW-Authenticate", `Basic realm="mybankapi", charset="UTF-8"`)
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, withKey(r, id))
	})
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'unsafe-inline' https://cdn.jsdelivr.net/npm/highcharts@12.6.2/; style-src 'unsafe-inline'; connect-src 'self'")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("GET /showbanks", s.showbanks)
	mux.HandleFunc("GET /api/accounts", s.accounts)
	mux.HandleFunc("GET /api/operations", s.operations)
	mux.HandleFunc("GET /api/monthly", s.monthly)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/sync", s.syncNow)
	mux.HandleFunc("POST /api/settings/web/off", s.webOff)
	mux.HandleFunc("GET /api/settings/schedule", s.getSchedule)
	mux.HandleFunc("POST /api/settings/schedule", s.setSchedule)
	mux.HandleFunc("GET /api/settings/keys", s.listKeys)
	mux.HandleFunc("POST /api/settings/keys", s.createKey)
	mux.HandleFunc("POST /api/settings/keys/regenerate", s.regenerateKey)
	mux.HandleFunc("POST /api/settings/keys/delete", s.deleteKey)
	mux.HandleFunc("GET /api/settings/accounts", s.listManaged)
	mux.HandleFunc("POST /api/settings/rename", s.rename)
	mux.HandleFunc("POST /api/settings/remove", s.remove)
	mux.HandleFunc("GET /api/settings/banks", s.listBanks)
	mux.HandleFunc("POST /api/settings/link", s.linkStart)
	mux.HandleFunc("POST /api/settings/link/finish", s.linkFinish)
	secured := s.auth(http.NewCrossOriginProtection().Handler(s.webOnly(mux)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			writeJSON(w, 200, map[string]string{"status": "ok"})
			return
		}
		secured.ServeHTTP(w, r)
	})
}

func cmdServe() error {
	addr := os.Getenv("MYBANKAPI_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := initKeys(db, os.Getenv("API_KEY")); err != nil {
		return err
	}
	s := &server{db: db}

	// A wrong MYBANKAPI_SYNC_INTERVAL stops the start.
	if _, err := parseInterval(os.Getenv("MYBANKAPI_SYNC_INTERVAL")); err != nil {
		return err
	}
	go s.autoSync()
	log.Printf("listening on %s", addr)
	srv := &http.Server{Addr: addr, Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}
