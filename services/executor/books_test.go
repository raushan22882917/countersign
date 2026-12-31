package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"countersign/packages/catalog"
)

// Accounting, Canva and Docker Hub: sign-in, facts, the exact change, and every outcome.
func TestBooksAndFiles(t *testing.T) {
	const (
		zoho = "https://www.zohoapis.in/books/v3/invoices"
		xero = "https://api.xero.com/api.xro/2.0/Invoices"
		qb   = "https://sandbox-quickbooks.api.intuit.com/v3/company/4620816365/"
		can  = "https://api.canva.com/rest/v1/"
		hub  = "https://hub.docker.com/v2/"
	)
	three := "client-id-1:client-secret:first-refresh"
	accounts := map[string]AccountCfg{
		"dockerhub": {TokenFile: saved(t, "dckr_oat_abcdefghijk"), Scope: "acme"}, "zohobooks": {TokenFile: saved(t, three), Scope: "in:60001234"},
		"xero": {TokenFile: saved(t, strings.Repeat("A", 32)+":"+strings.Repeat("s", 40))}, "quickbooks": {TokenFile: saved(t, three), Scope: "sandbox:4620816365"}, "canva": {TokenFile: saved(t, three)},
	}
	reads := map[string]string{
		zoho + "?organization_id=60001234&per_page=1":          `{"code":0}`,
		zoho + "/77?organization_id=60001234":                  `{"code":0,"invoice":{"invoice_id":"77","invoice_number":"INV-7","customer_name":"Acme","status":"sent","total":40.60,"currency_code":"INR","payment_made":0}}`,
		xero + "?page=1&pageSize=1":                            `{}`,
		xero + "/" + guid:                                      `{"Invoices":[{"InvoiceID":"` + guid + `","InvoiceNumber":"INV-6","Type":"ACCREC","Status":"AUTHORISED","Total":148062.76,"AmountPaid":0.00,"CurrencyCode":"NZD","Contact":{"Name":"Acme"}}]}`,
		qb + "query?query=select+Id+from+Invoice+maxresults+1": `{}`,
		qb + "invoice/129":                                     `{"Invoice":{"Id":"129","SyncToken":"3","DocNumber":"1037","TotalAmt":362.07,"Balance":362.07,"CustomerRef":{"value":"1","name":"Acme"},"CurrencyRef":{"value":"USD"}}}`,
		can + "designs?limit=1":                                `{}`,
		can + "designs/DAF1":                                   `{"design":{"id":"DAF1","title":"Poster","page_count":3,"created_at":1377396000}}`,
		can + "folders/FAF1":                                   `{"folder":{"id":"FAF1","name":"Holiday","created_at":1377396000}}`,
		can + "folders/FAF1/items":                             `{"items":[{"type":"design","design":{"title":"Poster"}},{"type":"folder","folder":{"name":"Old"}},{"type":"image"}]}`,
		hub + "namespaces/acme/repositories?page_size=1":       `{}`,
		hub + "namespaces/acme/repositories/shop":              `{"name":"shop","namespace":"acme","is_private":false}`,
		hub + "orgs/acme/members?page_size=100&search=sam":     `{"results":[{"username":"sammy","role":"Owner"},{"username":"sam","role":"Member","groups":["dev","ops"]}]}`,
		hub + "orgs/acme/members?page_size=100&search=nobody":  `{"results":[{"username":"nobody2"}]}`,
	}
	one := func(k, v string) map[string]string { return map[string]string{k: v} }
	for _, c := range []struct {
		op                       string
		params                   map[string]string
		fact, want, change, send string
		status                   int
		answer                   string // empty if the status alone confirms
	}{
		{"dockerhub.repository.delete", one("repository", "shop"), "Visible to", "everyone", "DELETE " + hub + "namespaces/acme/repositories/shop", "", 202, ""},
		{"dockerhub.member.remove", one("username", "sam"), "Teams", "dev, ops", "DELETE " + hub + "orgs/acme/members/sam", "", 204, ""},
		{"dockerhub.member.make_owner", one("username", "sam"), "Role now", "Member", "PUT " + hub + "orgs/acme/members/sam", `{"role":"owner"}`, 200, `{"role":"Owner"}`},
		{"zohobooks.invoice.void", one("invoice", "77"), "Total", "40.60 INR", "POST " + zoho + "/77/status/void?organization_id=60001234", "", 200, `{"code":0}`},
		{"zohobooks.invoice.delete", one("invoice", "77"), "Customer", "Acme", "DELETE " + zoho + "/77?organization_id=60001234", "", 200, `{"code":0}`},
		{"xero.invoice.void", one("invoice", guid), "Kind", "sales invoice", "POST " + xero + "/" + guid, `{"InvoiceID":"` + guid + `","Status":"VOIDED"}`, 200, `{"Invoices":[{"Status":"VOIDED"}]}`},
		{"quickbooks.invoice.void", one("invoice", "129"), "Version", "3", "POST " + qb + "invoice?operation=void", `{"Id":"129","SyncToken":"3"}`, 200, `{"Invoice":{"Id":"129","TotalAmt":0}}`},
		{"quickbooks.invoice.delete", one("invoice", "129"), "Total", "362.07 USD", "POST " + qb + "invoice?operation=delete", `{"Id":"129","SyncToken":"3"}`, 200, `{"Invoice":{"Id":"129","status":"Deleted"}}`},
		{"canva.design.delete", one("design", "DAF1"), "Pages", "3", "DELETE " + can + "designs/DAF1", "", 204, ""},
		{"canva.folder.delete", one("folder", "FAF1"), "Contains", "3: Old, Poster, untitled image", "DELETE " + can + "folders/FAF1", "", 204, ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			op, err := catalog.Validate(c.op, c.params)
			if err != nil {
				t.Fatal(err)
			}
			cfg := accounts[op.Provider]
			cfg.Provider = op.Provider
			p, err := openProvider(cfg, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			var api *client
			switch x := p.(type) {
			case *DockerHub:
				api = x.client
			case *Zoho:
				api = x.client
			case *Xero:
				api = x.client
			case *QuickBooks:
				api = x.client
			case *Canva:
				api = x.client
			}
			status, answer, gone, signIns, last, sent := c.status, c.answer, false, 0, "", ""
			api.http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
				b := []byte{}
				if q.Body != nil {
					b, _ = io.ReadAll(q.Body)
				}
				host := q.URL.Host + q.URL.Path
				if strings.HasSuffix(host, "/token") || strings.HasSuffix(host, "/tokens/bearer") {
					signIns++
					id, secret, _ := q.BasicAuth()
					want := map[string]bool{
						"hub.docker.com/v2/auth/token":                      string(b) == `{"identifier":"acme","secret":"dckr_oat_abcdefghijk"}`,
						"accounts.zoho.in/oauth/v2/token":                   string(b) == "client_id=client-id-1&client_secret=client-secret&grant_type=refresh_token&refresh_token=first-refresh",
						"identity.xero.com/connect/token":                   string(b) == "grant_type=client_credentials&scope=accounting.invoices" && id != "" && secret != "",
						"oauth.platform.intuit.com/oauth2/v1/tokens/bearer": string(b) == "grant_type=refresh_token&refresh_token=first-refresh" && id == "client-id-1" && secret == "client-secret",
						"api.canva.com/rest/v1/oauth/token":                 string(b) == "grant_type=refresh_token&refresh_token=first-refresh" && id == "client-id-1" && secret == "client-secret",
					}
					if !want[host] {
						t.Error("wrong sign-in", host, string(b))
					}
					io.WriteString(w, `{"access_token":"short-lived","refresh_token":"second-refresh","expires_in":3600}`)
					return
				}
				word := "Bearer"
				if op.Provider == "zohobooks" {
					word = "Zoho-oauthtoken"
				}
				if q.Header.Get("Authorization") != word+" short-lived" {
					t.Error("wrong key", q.URL, q.Header.Get("Authorization"))
				}
				if q.Method == "GET" {
					if v, ok := reads[q.URL.String()]; ok && !gone {
						io.WriteString(w, v)
						return
					}
					w.WriteHeader(404)
					return
				}
				last, sent = q.Method+" "+q.URL.String(), string(b)
				w.WriteHeader(status)
				io.WriteString(w, answer)
			})
			ctx := context.Background()
			if err := p.(interface{ Check(context.Context) error }).Check(ctx); err != nil {
				t.Fatal(err)
			}
			f, err := p.Inspect(ctx, c.op, c.params)
			if err != nil || f[c.fact] != c.want || last != "" {
				t.Fatal(f, err, last)
			}
			if done, err := p.Execute(ctx, c.op, c.params); err != nil || done == "" || last != c.change || !sameJSON(sent, c.send) {
				t.Fatal(last, sent, err)
			}
			for s, want := range map[int]string{400: "failure", 401: "failure", 403: "failure", 500: "unknown"} {
				status = s
				if done, err := p.Execute(ctx, c.op, c.params); outcome(err) != want || done != "" {
					t.Fatal(s, done, err)
				}
			}
			if c.answer != "" {
				for _, a := range []string{`{}`, `not json`} {
					status, answer = 200, a
					if _, err := p.Execute(ctx, c.op, c.params); outcome(err) != "unknown" {
						t.Fatal(a, err)
					}
				}
			}
			if signIns != 1 {
				t.Fatal("signed in", signIns, "times")
			}
			gone = true
			if _, err := p.Inspect(ctx, c.op, c.params); err == nil {
				t.Fatal("accepted a target that is not there")
			}
			gone = false
			// Targets that must be refused before anyone is asked.
			for at, bad := range map[string]map[string]string{
				"zohobooks.invoice.void":      {zoho + "/77?organization_id=60001234": `{"invoice":{"invoice_id":"77","status":"void","total":1}}`},
				"zohobooks.invoice.delete":    {zoho + "/77?organization_id=60001234": `{"invoice":{"invoice_id":"77","status":"paid","total":1,"payment_made":1}}`},
				"xero.invoice.void":           {xero + "/" + guid: `{"Invoices":[{"InvoiceID":"` + guid + `","Status":"AUTHORISED","Total":5,"AmountPaid":2}]}`},
				"quickbooks.invoice.void":     {qb + "invoice/129": `{"Invoice":{"Id":"129","SyncToken":"3","TotalAmt":0}}`},
				"dockerhub.member.make_owner": {hub + "orgs/acme/members?page_size=100&search=sam": `{"results":[{"username":"sam","role":"Owner"}]}`},
				"dockerhub.member.remove":     {hub + "orgs/acme/members?page_size=100&search=sam": `{"results":[{"username":"sammy","role":"Member"}]}`},
			} {
				if at != c.op {
					continue
				}
				for k, v := range bad {
					old := reads[k]
					reads[k] = v
					if f, err := p.Inspect(ctx, c.op, c.params); err == nil {
						t.Error("accepted", f)
					}
					reads[k] = old
				}
			}
		})
	}
	for _, c := range []AccountCfg{{Provider: "dockerhub", Scope: "../x"}, {Provider: "zohobooks", Scope: "evil.test/:12345"}, {Provider: "zohobooks", Scope: "in"}, {Provider: "quickbooks", Scope: "live:1/../2"}, {Provider: "quickbooks", Scope: "4620816365"}} {
		c.TokenFile = keyFile(t)
		if _, err := openProvider(c, t.TempDir()); err == nil {
			t.Error("accepted scope", c)
		}
	}
}

// intuit is a stand-in that, like the real one, accepts only the newest key.
type intuit struct {
	sync.Mutex
	n       int
	refuse  bool
	seconds int
}

func (i *intuit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i.Lock()
	defer i.Unlock()
	if i.refuse || r.PostFormValue("refresh_token") != fmt.Sprintf("refresh-%d", i.n) {
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	i.n++
	json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("token-%d", i.n), "refresh_token": fmt.Sprintf("refresh-%d", i.n), "expires_in": i.seconds})
}

func TestRotatingSignIn(t *testing.T) {
	fake := &intuit{seconds: 3600}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	dir, ctx, key := t.TempDir(), context.Background(), "client-id-1:client-secret:refresh-0"
	open := func() func(context.Context, string) (string, error) {
		return rotating(srv.Client(), dir, "QuickBooks", srv.URL)
	}
	// Separate programs share one saved sign-in and never spend a key twice.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if tok, err := open()(ctx, key); err != nil || tok != "token-1" {
				t.Error(tok, err)
			}
		})
	}
	wg.Wait()
	if fake.n != 1 {
		t.Fatal("signed in", fake.n, "times")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "signins", "*"))
	for _, f := range files {
		if s, _ := os.Stat(f); s.Mode().Perm() != 0o600 {
			t.Error(f, s.Mode())
		}
	}
	if len(files) != 2 { // the sign-in and its lock; no leftovers
		t.Error(files)
	}
	saved := files[0]
	expire := func() {
		b, _ := os.ReadFile(saved)
		var s savedSignIn
		json.Unmarshal(b, &s)
		s.Token = ""
		b, _ = json.Marshal(s)
		os.WriteFile(saved, b, 0o600)
	}
	// After a restart the newest key is used, not the one that was typed in.
	for want := 2; want < 4; want++ {
		expire()
		if tok, err := open()(ctx, key); err != nil || tok != fmt.Sprintf("token-%d", want) {
			t.Fatal(tok, err)
		}
	}
	// A caller that gives up must not lose the new key.
	expire()
	gone, cancel := context.WithCancel(ctx)
	cancel()
	open()(gone, key)
	if tok, err := open()(ctx, key); err != nil {
		t.Fatal("the new key was lost", tok, err)
	}
	// A refusal changes nothing that is saved, and is a plain failure.
	expire()
	before, _ := os.ReadFile(saved)
	fake.refuse = true
	if _, err := open()(ctx, key); outcome(err) != "failure" || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(saved); string(after) != string(before) {
		t.Fatal("a refusal changed the saved sign-in")
	}
	fake.refuse = false
	// If the new key could not be saved, the old one must not be spent.
	os.Chmod(filepath.Dir(saved), 0o500)
	n := fake.n
	_, err := open()(ctx, key)
	os.Chmod(filepath.Dir(saved), 0o700)
	if err == nil || fake.n != n {
		t.Fatal("spent a key that could not be replaced", err)
	}
	os.WriteFile(saved, []byte("{"), 0o600)
	if _, err := open()(ctx, key); err == nil || fake.n != n {
		t.Fatal("used a damaged sign-in", err)
	}
}
