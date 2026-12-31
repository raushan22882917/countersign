package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVisitorsSeeTheFrontPage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><p>dashboard</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	site, err := staticSite(dir)
	if err != nil {
		t.Fatal(err)
	}
	get := func(cookie bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		if cookie {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "anything"})
		}
		w := httptest.NewRecorder()
		site.ServeHTTP(w, r)
		return w
	}
	if w := get(false); w.Code != http.StatusFound || w.Header().Get("Location") != "/welcome/" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("visitor got %d %v", w.Code, w.Header())
	}
	if w := get(true); w.Code != http.StatusOK {
		t.Fatalf("someone with a session got %d", w.Code)
	}
}
