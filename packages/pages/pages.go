// Package pages serves a folder of static files with a strict content policy.
package pages

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var inline = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// Handler hashes the inline scripts of every page at start-up, so nothing else
// can run. Each page allows only its own.
func Handler(dir, connect string) (http.Handler, error) {
	csp := map[string]string{} // by address
	policy := func(script string) string {
		return "default-src 'none'; script-src 'self'" + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self' " + connect +
			"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; manifest-src 'self'"
	}
	var missing []byte
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		script, seen := "", map[string]bool{}
		for _, m := range inline.FindAllSubmatch(b, -1) {
			if len(m[1]) > 0 {
				h := sha256.Sum256(m[1])
				if s := " 'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"; !seen[s] {
					seen[s] = true
					script += s
				}
			}
		}
		rel, err := filepath.Rel(dir, p)
		at := "/" + filepath.ToSlash(rel)
		csp[at] = policy(script)
		if at == "/404.html" {
			missing = b
		}
		if strings.HasSuffix(at, "/index.html") {
			csp[strings.TrimSuffix(at, "index.html")] = csp[at]
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", 405)
			return
		}
		h := w.Header()
		rule, page := csp[r.URL.Path]
		if !page {
			rule = policy("")
		}
		h.Set("Content-Security-Policy", rule)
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
		if name, ok := strings.CutPrefix(r.URL.Path, "/downloads/"); ok && name != "SHA256SUMS" {
			program := "countersign"
			if strings.HasPrefix(name, "worlo-keys-") {
				program = "worlo-keys"
			}
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Content-Disposition", `attachment; filename="`+program+`"`)
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15 * time.Minute)) // slow connections
		}
		if name := filepath.Join(dir, filepath.FromSlash(path.Clean("/"+r.URL.Path))); !page && missing != nil {
			if _, err := os.Stat(name); err != nil {
				h.Set("Content-Security-Policy", csp["/404.html"])
				h.Set("Content-Type", "text/html; charset=utf-8")
				h.Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNotFound)
				if r.Method == http.MethodGet {
					w.Write(missing)
				}
				return
			}
		}
		files.ServeHTTP(w, r)
	}), nil
}

// Healthy asks a server on this machine whether it is well. Containers use it.
func Healthy(address string) error {
	c := http.Client{Timeout: 3 * time.Second}
	r, err := c.Get(address)
	if err != nil {
		return err
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return errors.New(r.Status)
	}
	return nil
}
