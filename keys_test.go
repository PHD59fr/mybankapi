package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKeys(t *testing.T) {
	t.Setenv("MYBANKAPI_DATA", t.TempDir())
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if initKeys(db, "") == nil {
		t.Fatal("a server without any key must not start")
	}
	if err := initKeys(db, "first-key"); err != nil {
		t.Fatal(err)
	}
	// The environment is ignored once a key exists.
	if err := initKeys(db, "other-key"); err != nil {
		t.Fatal(err)
	}
	h := (&server{db: db}).handler()
	send := func(method, path, key, body string, want int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Api-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	value := func(body string) string {
		var out struct{ Key string }
		if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Key) != 64 {
			t.Fatal(body, err)
		}
		return out.Key
	}
	const keys = "/api/settings/keys"
	send("GET", keys, "other-key", "", http.StatusUnauthorized)
	send("POST", keys+"/delete", "first-key", `{"id":1}`, http.StatusConflict)

	second := value(send("POST", keys, "first-key", `{"name":"script"}`, 200))
	if body := send("GET", keys, second, "", 200); !strings.Contains(body, `"name":"script"`) || strings.Contains(body, second) {
		t.Fatal(body)
	}
	send("POST", keys+"/delete", second, `{"id":1}`, 200)
	send("GET", keys, "first-key", "", http.StatusUnauthorized)

	third := value(send("POST", keys+"/regenerate", second, `{"id":2}`, 200))
	send("GET", keys, second, "", http.StatusUnauthorized)
	send("GET", keys, third, "", 200)
}
