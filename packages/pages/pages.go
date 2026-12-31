// Package pages serves a folder of static files with a strict content policy.
package pages

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var inline = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// Handler hashes every inline script at start-up, so nothing else can run.
func Handler(dir, connect string) (http.Handler, error) {
	hashes := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := os.ReadFile(p)
		for _, m := range inline.FindAllSubmatch(b, -1) {
			if len(m[1]) > 0 {
				h := sha256.Sum256(m[1])
				hashes["'sha256-"+base64.StdEncoding.EncodeToString(h[:])+"'"] = true
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	script := "'self'"
	for h := range hashes {
		script += " " + h
	}
	csp := "default-src 'none'; script-src " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self' " + connect +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; manifest-src 'self'"
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", 405)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/_next/static/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if strings.HasSuffix(r.URL.Path, ".webmanifest") {
			h.Set("Content-Type", "application/manifest+json")
		}
		if strings.HasPrefix(r.URL.Path, "/downloads/countersign-") {
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Content-Disposition", `attachment; filename="countersign"`)
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15 * time.Minute)) // slow connections
		}
		files.ServeHTTP(w, r)
	}), nil
}
