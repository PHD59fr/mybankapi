package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManageAccounts(t *testing.T) {
	t.Setenv("MYBANKAPI_DATA", t.TempDir())
	t.Setenv("MYBANKAPI_CONFIG", t.TempDir())
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var first, second account
	first.UID, first.Currency = "uid-111111", "EUR"
	second.UID, second.Currency = "uid-222222", "EUR"
	if err := saveSessions(map[string]session{"N26": {Accounts: []account{first, second}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO balances VALUES('N26 EUR 111111','2026-12-02T10:00:00Z','XPCD',42,'EUR')`); err != nil {
		t.Fatal(err)
	}
	if err := addKey(db, "test", "test-token"); err != nil {
		t.Fatal(err)
	}
	h := (&server{db: db}).handler()
	send := func(method, path, body string, want int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Api-Key", "test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const list = "/api/settings/accounts"
	send("POST", "/api/settings/rename", `{"account":"N26 EUR 111111","label":"Joint"}`, http.StatusOK)
	for _, path := range []string{list, "/api/accounts"} {
		if body := send("GET", path, "", 200); !strings.Contains(body, `"label":"Joint"`) {
			t.Fatal(path, body)
		}
	}
	// The custom name shows in /showbanks, and bank names keep all their words.
	if _, err := db.Exec(`INSERT INTO operations VALUES('N26 EUR 111111','a','2026-12-02',-5,'EUR','Coffee','BOOK','{}')`); err != nil {
		t.Fatal(err)
	}
	if body := send("GET", "/showbanks", "", 200); !strings.Contains(body, `"account":"Joint","connection":"N26"`) {
		t.Fatal(body)
	}
	if got := bankOf("Banque Populaire EUR 111111"); got != "Banque Populaire" {
		t.Fatal(got)
	}
	// Unlinking keeps the history, unless asked to delete it.
	send("POST", "/api/settings/remove", `{"account":"N26 EUR 111111"}`, 200)
	if body := send("GET", list, "", 200); !strings.Contains(body, `"linked":false`) || !strings.Contains(body, "222222") {
		t.Fatal(body)
	}
	send("POST", "/api/settings/remove", `{"account":"N26 EUR 111111","history":true}`, 200)
	if body := send("GET", list, "", 200); strings.Contains(body, "111111") {
		t.Fatal(body)
	}
	send("POST", "/api/settings/link/finish", `{"address":"https://localhost/?code=x"}`, http.StatusConflict)
	send("POST", "/api/settings/rename", `not json`, http.StatusBadRequest)
}
