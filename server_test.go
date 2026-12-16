package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServer(t *testing.T) {
	t.Setenv("MYBANKAPI_DATA", t.TempDir())
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`INSERT INTO operations VALUES('N26 EUR 1','a','2026-12-02',-500,'EUR','Rent','BOOK','{}');
		INSERT INTO balances VALUES('N26 EUR 1','2026-12-02T10:00:00Z','XPCD',42,'EUR')`); err != nil {
		t.Fatal(err)
	}
	if err := addKey(db, "test", "test-token-0123456789"); err != nil {
		t.Fatal(err)
	}
	h := (&server{db: db}).handler()
	get := func(method, path, token string, headers ...string) (int, string) {
		r := httptest.NewRequest(method, path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const ok = "test-token-0123456789"
	if code, _ := get("GET", "/health", ""); code != 200 {
		t.Fatal("health", code)
	}
	if code, _ := get("GET", "/showbanks", "", "X-Api-Key", ok); code != 200 {
		t.Fatal("X-Api-Key", code)
	}
	for _, path := range []string{"/", "/api/accounts", "/api/operations"} {
		if code, _ := get("GET", path, "wrong"); code != http.StatusUnauthorized {
			t.Fatal(path, code)
		}
	}
	for path, want := range map[string]string{
		"/":                         "<title>",
		"/api/accounts":             `"balance":42`,
		"/api/operations?q=ren":     `"total":1`,
		"/api/operations?offset=99": `"items":[]`,
		"/api/monthly":              `"out":-500`,
		"/showbanks":                `"from":"Rent","amount":"-500,00","date":"02/12/2026","account":"N26 EUR 1","connection":"N26"`,
	} {
		if code, body := get("GET", path, ok); code != 200 || !strings.Contains(body, want) {
			t.Fatal(path, code, body)
		}
	}
	if code, _ := get("POST", "/api/sync", ok, "Sec-Fetch-Site", "cross-site"); code != http.StatusForbidden {
		t.Fatal("cross-site request accepted", code)
	}
}

func TestPSUHeaders(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/sync", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("User-Agent", "curl/8")
	if psu := psuHeaders(r); psu != nil {
		t.Fatalf("a script is not a present user: %v", psu)
	}
	r.Header.Set("User-Agent", "Mozilla/5.0")
	if got := psuHeaders(r).Get("Psu-Ip-Address"); got != "192.0.2.1" {
		t.Fatalf("address = %q", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	if got := psuHeaders(r).Get("Psu-Ip-Address"); got != "203.0.113.7" {
		t.Fatalf("forwarded address = %q", got)
	}
}
