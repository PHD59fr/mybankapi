package main

import (
	"net/http/httptest"
	"testing"
)

func TestWebOff(t *testing.T) {
	t.Setenv("MYBANKAPI_DATA", t.TempDir())
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := addKey(db, "test", "test-token"); err != nil {
		t.Fatal(err)
	}
	h := (&server{db: db}).handler()
	check := func(method, path string, want int) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Api-Key", "test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(method, path, w.Code, w.Body.String())
		}
	}
	check("GET", "/", 200)
	check("POST", "/api/settings/web/off", 200)
	check("GET", "/", 404)
	check("GET", "/api/settings/keys", 404)
	check("GET", "/api/accounts", 200)
	check("GET", "/showbanks", 200)
	if err := cmdWeb("on"); err != nil {
		t.Fatal(err)
	}
	check("GET", "/", 200)
}
