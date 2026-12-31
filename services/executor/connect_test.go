package main

import (
	"bufio"
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

func testHome(t *testing.T) Home {
	t.Helper()
	h := Home(t.TempDir())
	if err := h.make(); err != nil {
		t.Fatal(err)
	}
	if err := h.save(Config{ControlURL: "https://worlo.example", Org: "org_1", Approver: core.Site{Origin: "https://approve.example", RPID: "approve.example"}}); err != nil {
		t.Fatal(err)
	}
	return h
}

func typing(t *testing.T, s string) {
	old := typed
	typed = bufio.NewReader(strings.NewReader(s))
	t.Cleanup(func() { typed = old })
}

// answered plays the background program that took over the newest settings.
func answered(t *testing.T, h Home) {
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go func() {
		for ctx.Err() == nil {
			if s := h.stamp(); h.state().Config != s {
				h.report(s, nil)
			}
		}
	}()
}

func TestEveryProviderCanBeConnected(t *testing.T) {
	for t2, op := range catalog.All {
		if _, ok := recipes[op.Provider]; !ok && op.Provider != "sandbox" {
			t.Errorf("%s: worlo-keys connect does not know %s", t2, op.Provider)
		}
	}
	for p, r := range recipes {
		if len(startRules(p)) == 0 {
			t.Errorf("%s has no operations", p)
		}
		if len(r.paste) == 0 && r.key == nil {
			t.Errorf("%s asks for no key", p)
		}
	}
}

func TestConnectGitHubOnThisComputer(t *testing.T) {
	good, api := "github_pat_good1", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api = r.Header.Get("Authorization")
		if !strings.HasPrefix(api, "Bearer github_pat_good") {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Github-Authentication-Token-Expiration", "2027-01-30")
		w.Write([]byte("{}"))
	}))
	defer srv.Close()
	githubBase = srv.URL
	defer func() { githubBase = "https://api.github.com" }()
	h, ctx := testHome(t), context.Background()
	answered(t, h)

	typing(t, good+"\n")
	if err := h.connect(ctx, []string{"github", "acme/shop"}); err != nil {
		t.Fatal(err)
	}
	file := h.path("keys", "github-acme__shop.key")
	if b, _ := os.ReadFile(file); string(b) != good+"\n" {
		t.Fatalf("saved %q", b)
	}
	c, err := loadConfig(h.config())
	if err != nil || c.Accounts["github:acme/shop"].TokenFile != file || c.Rules["github.repository.delete"].MinApprovals != 2 || c.Rules["github.repository.add_admin"].MinApprovals != 1 {
		t.Fatalf("%v %+v", err, c)
	}
	// Nobody else on the computer can open any of it.
	filepath.WalkDir(h.path(), func(p string, d fs.DirEntry, err error) error {
		if i, e := d.Info(); err != nil || e == nil && i.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is open to others: %v", p, i.Mode())
		}
		return nil
	})
	// A changed rule survives, and a bad key changes nothing.
	c.Rules["github.repository.add_admin"] = core.Rule{MinApprovals: 3, Groups: []string{"owners"}}
	h.save(c)
	before := h.stamp()
	for _, key := range []string{"ghp_classic", "github_pat_bad", ""} {
		typing(t, key+"\n")
		if err := h.connect(ctx, []string{"github", "acme/shop"}); err == nil || h.stamp() != before {
			t.Errorf("%q: %v", key, err)
		} else if key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("the error shows the key: %v", err)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != good+"\n" {
		t.Errorf("a refused key replaced the good one")
	}
	typing(t, "github_pat_good2\n")
	if err := h.connect(ctx, []string{"github", "acme/shop"}); err != nil {
		t.Fatal(err)
	}
	if c, _ = loadConfig(h.config()); c.Rules["github.repository.add_admin"].MinApprovals != 3 {
		t.Error("a rule the user changed was replaced")
	}
	if err := h.remove(ctx, []string{"github:acme/shop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the key is still there")
	}
}

func TestConnectRefusesBadNames(t *testing.T) {
	h := testHome(t)
	for _, a := range [][]string{{}, {"nothing", "x"}, {"github", "../etc/passwd"}, {"github", "a/b/c"}, {"vercel", "../x"}, {"vercel", "Shop"}, {"vercel"}, {"vercel", "a", "b"}, {"aws", "123"}, {"okta", "a", "evil.com"}, {"paypal", "a", "liveish"}, {"slack", "x"}} {
		if err := h.connect(context.Background(), a); err == nil {
			t.Errorf("%v was accepted", a)
		}
	}
}

func TestAddresses(t *testing.T) {
	for s, ok := range map[string]bool{"https://worlo.example": true, "https://worlo.example/": true, "http://localhost:8080": true, "http://worlo.example": false, "https://me@worlo.example": false, "worlo.example": false, "https://worlo.example/x": false, "": false} {
		if _, err := controlAddress(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// The copy on Worlo's own server must not start with a user's key.
func TestServerRefusesKeys(t *testing.T) {
	t.Setenv("PRACTICE_ONLY", "1")
	h := testHome(t)
	for name, c := range map[string]Config{
		"token":    {Accounts: map[string]AccountCfg{"vercel:a": {Provider: "vercel", TokenFile: "/k"}}},
		"no file":  {Accounts: map[string]AccountCfg{"aws:1": {Provider: "aws", AccountID: "1"}}},
		"disguise": {Accounts: map[string]AccountCfg{"sandbox:a": {Provider: "sandbox", TokenFile: "/k"}}},
		"slack":    {SlackFile: "/k"},
	} {
		c.Approver.Origin = "https://approve.example"
		h.save(c)
		if _, err := loadConfig(h.config()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	h.save(Config{Approver: core.Site{Origin: "https://approve.example"}, Accounts: map[string]AccountCfg{"sandbox:demo": {Provider: "sandbox"}}})
	if _, err := loadConfig(h.config()); err != nil {
		t.Errorf("practice was refused: %v", err)
	}
}
