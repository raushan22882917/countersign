package main

import (
	"net/http"

	"countersign/packages/pages"
)

// staticSite serves the dashboard. A visitor with no session sees the front page
// first. This only picks a page to show: every answer from the API checks the session.
func staticSite(dir string) (http.Handler, error) {
	site, err := pages.Handler(dir, "")
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if _, err := r.Cookie(cookieName); err != nil {
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, "/welcome/", http.StatusFound)
				return
			}
		}
		site.ServeHTTP(w, r)
	}), nil
}
