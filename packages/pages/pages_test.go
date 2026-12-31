package pages

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEachPageAllowsOnlyItsOwnScripts(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "a"), 0o700)
	for name, text := range map[string]string{"index.html": "<script>one()</script>", "a/index.html": "<script>two()</script>", "404.html": "<script>three()</script>gone", "x.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := Handler(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for at, want := range map[string]int{"/": 200, "/a/": 200, "/nothing/": 404, "/x.txt": 200, "/../../etc/passwd": 404} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = at
		h.ServeHTTP(w, r)
		rule := w.Header().Get("Content-Security-Policy")
		if w.Code != want || !strings.Contains(rule, "default-src 'none'") {
			t.Fatal(at, w.Code, rule)
		}
		n := strings.Count(rule, "sha256-")
		if at == "/x.txt" && n != 0 || at != "/x.txt" && n != 1 || n == 1 && want == 200 && seen[rule] {
			t.Fatal(at, "has the wrong scripts:", rule)
		}
		seen[rule] = true
		if want == 404 && !strings.Contains(w.Body.String(), "gone") {
			t.Fatal(at, "did not show the page for missing addresses")
		}
	}
}
