package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"countersign/packages/catalog"
)

// app is a stand-in for one provider: answers by path, and what it was last sent.
type app struct {
	reads       map[string]string // path and query, or a search text
	status      int
	answer      string
	last, sent  string
	wantKey     string
	header, val string
	t           *testing.T
}

func (a *app) serve(w http.ResponseWriter, q *http.Request) {
	b := []byte{}
	if q.Body != nil {
		b, _ = io.ReadAll(q.Body)
	}
	if strings.HasSuffix(q.URL.Path, "/oauth2/token") {
		f, _ := url.ParseQuery(string(b))
		if f.Get("client_secret") != "0123456789ABCDEF" || f.Get("grant_type") != "client_credentials" {
			w.WriteHeader(400)
			return
		}
		io.WriteString(w, `{"access_token":"short-lived"}`)
		return
	}
	if q.Header.Get("Authorization") != "Bearer "+a.wantKey || a.header != "" && q.Header.Get(a.header) != a.val {
		a.t.Error("wrong headers for", q.URL)
	}
	if q.Method == "GET" {
		at := q.URL.String()
		if s := q.URL.Query().Get("q"); s != "" {
			at = s
		}
		for k, v := range a.reads {
			if strings.HasSuffix(at, k) {
				io.WriteString(w, v)
				return
			}
		}
		w.WriteHeader(404)
		return
	}
	a.last, a.sent = q.Method+" "+q.URL.String(), string(b)
	w.WriteHeader(a.status)
	io.WriteString(w, a.answer)
}

func TestBusinessApps(t *testing.T) {
	page, chan1, uid := "be633bf1dfa0436db259571129a590e5", "C0123456789", "0051D000000Abcd"
	dashed, sfKey := "be633bf1-dfa0-436d-b259-571129a590e5", strings.Repeat("k", 30)+":0123456789ABCDEF"
	slack := map[string]string{"conversations.info?channel=" + chan1: `{"ok":true,"channel":{"id":"` + chan1 + `","name":"deals","is_private":true,"is_ext_shared":false,"created":1449252889}}`, "conversations.list?limit=1": `{"ok":true}`}
	notion := map[string]string{"/users/me": `{}`, "/v1/pages/" + page: `{"id":"` + dashed + `","in_trash":false,"url":"https://notion.so/x","public_url":null,"properties":{"Name":{"type":"title","title":[{"plain_text":"Pay"},{"plain_text":"roll"}]}}}`,
		"/children?page_size=100": `{"has_more":false,"results":[{"type":"paragraph"},{"child_page":{"title":"2026"}},{"child_database":{"title":"Staff"}}]}`,
		"/v1/databases/" + page:   `{"id":"` + dashed + `","in_trash":false,"title":[{"plain_text":"Staff"}],"data_sources":[{"name":"People"}]}`}
	sf := map[string]string{"SELECT Id FROM User LIMIT 1": `{"totalSize":1,"records":[{}]}`,
		"FROM User WHERE Id = '" + uid + "'":                           `{"totalSize":1,"records":[{"Name":"Sam","Username":"sam@acme.test","IsActive":true,"Profile":{"Name":"Sales"}}]}`,
		"FROM PermissionSet WHERE Id = '0PS1D000000Abcd'":              `{"totalSize":1,"records":[{"Label":"Admin","PermissionsModifyAllData":true,"PermissionsViewAllData":true,"PermissionsManageUsers":false}]}`,
		"FROM Account WHERE Id = '001D000000INjVe'":                    `{"totalSize":1,"records":[{"Id":"001D000000INjVe","Name":"Acme","Owner":{"Name":"Sam"},"CreatedDate":"2026-01-01"}]}`,
		"FROM Contact WHERE AccountId = '001D000000INjVe'":             `{"totalSize":12,"records":[]}`,
		"FROM Opportunity WHERE AccountId = '001D000000INjVe'":         `{"totalSize":3,"records":[]}`,
		"SELECT COUNT() FROM Case WHERE AccountId = '001D000000INjVe'": `{"totalSize":0,"records":[]}`}
	hub := map[string]string{"contacts?limit=1": `{"results":[]}`, "contacts/512?properties=email,firstname,lastname,company": `{"id":"512","createdAt":"2026-01-01","properties":{"email":"a@b.test"}}`,
		"companies/512?properties=name,domain": `{"id":"512","properties":{"name":"Acme"}}`, "deals/512?properties=dealname,amount,dealstage": `{"id":"512","properties":{"dealname":"Big","amount":"900"}}`}
	host := "https://acme.my.salesforce.com" + salesforceData + "/sobjects/"
	for _, c := range []struct {
		op                       string
		params                   map[string]string
		reads                    map[string]string
		fact, want, change, send string
		status                   int
		answer                   string
	}{
		{"slack.channel.archive", map[string]string{"channel": chan1}, slack, "Name", "#deals", "POST https://slack.com/api/conversations.archive", `{"channel":"` + chan1 + `"}`, 200, `{"ok":true}`},
		{"slack.channel.invite_outsider", map[string]string{"channel": chan1, "email": "sam@partner.example"}, slack, "Already shared outside the company", "no", "POST https://slack.com/api/conversations.inviteShared", `{"channel":"` + chan1 + `","emails":["sam@partner.example"],"external_limited":true}`, 200, `{"ok":true}`},
		{"notion.page.trash", map[string]string{"page_id": page}, notion, "Pages directly inside", "2: 2026, Staff (database)", "PATCH https://api.notion.com/v1/pages/" + page, `{"in_trash":true}`, 200, `{"in_trash":true}`},
		{"notion.database.trash", map[string]string{"database_id": page}, notion, "Tables inside", "People", "PATCH https://api.notion.com/v1/databases/" + page, `{"in_trash":true}`, 200, `{"in_trash":true}`},
		{"salesforce.record.delete", map[string]string{"object": "Account", "record_id": "001D000000INjVe"}, sf, "Contacts", "12", "DELETE " + host + "Account/001D000000INjVe", "", 204, ""},
		{"salesforce.user.deactivate", map[string]string{"user_id": uid}, sf, "Profile", "Sales", "PATCH " + host + "User/" + uid, `{"IsActive":false}`, 204, ""},
		{"salesforce.permission_set.grant", map[string]string{"user_id": uid, "permission_set_id": "0PS1D000000Abcd"}, sf, "Can change all data", "yes", "POST " + host + "PermissionSetAssignment", `{"AssigneeId":"` + uid + `","PermissionSetId":"0PS1D000000Abcd"}`, 201, `{"id":"x","success":true}`},
		{"hubspot.contact.delete", map[string]string{"contact_id": "512"}, hub, "Email", "a@b.test", "DELETE https://api.hubapi.com/crm/objects/2026-03/contacts/512", "", 204, ""},
		{"hubspot.company.delete", map[string]string{"company_id": "512"}, hub, "Name", "Acme", "DELETE https://api.hubapi.com/crm/objects/2026-03/companies/512", "", 204, ""},
		{"hubspot.deal.delete", map[string]string{"deal_id": "512"}, hub, "Amount", "900", "DELETE https://api.hubapi.com/crm/objects/2026-03/deals/512", "", 204, ""},
		{"hubspot.contact.erase", map[string]string{"contact_id": "512"}, hub, "Record ID", "512", "POST https://api.hubapi.com/crm/objects/2026-03/contacts/gdpr-delete", `{"objectId":"512"}`, 204, ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			op, err := catalog.Validate(c.op, c.params)
			if err != nil {
				t.Fatal(err)
			}
			a, cfg := &app{reads: c.reads, status: c.status, answer: c.answer, wantKey: "test-key", t: t}, AccountCfg{Provider: op.Provider, TokenFile: keyFile(t)}
			switch op.Provider {
			case "salesforce":
				a.wantKey, cfg.TokenFile, cfg.Scope = "short-lived", saved(t, sfKey), "acme.my.salesforce.com"
			case "notion":
				a.header, a.val = "Notion-Version", "2026-03-11"
			}
			p, err := openProvider(cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			switch x := p.(type) {
			case *Slack:
				x.http.Transport = fakeCloud(a.serve)
			case *Notion:
				x.http.Transport = fakeCloud(a.serve)
			case *Salesforce:
				x.http.Transport = fakeCloud(a.serve)
			case *REST:
				x.http.Transport = fakeCloud(a.serve)
			}
			ctx := context.Background()
			if err := p.(interface{ Check(context.Context) error }).Check(ctx); err != nil {
				t.Fatal(err)
			}
			f, err := p.Inspect(ctx, c.op, c.params)
			if err != nil || f[c.fact] != c.want || a.last != "" {
				t.Fatal(f, err, a.last)
			}
			if done, err := p.Execute(ctx, c.op, c.params); err != nil || done == "" || a.last != c.change || !sameJSON(a.sent, c.send) {
				t.Fatal(a.last, a.sent, err)
			}
			for s, want := range map[int]string{403: "failure", 409: "failure", 500: "unknown"} {
				a.status = s
				if done, err := p.Execute(ctx, c.op, c.params); outcome(err) != want || done != "" {
					t.Fatal(s, done, err)
				}
			}
			if c.answer != "" { // a success that does not say so
				for _, answer := range []string{`{}`, `not json`} {
					a.status, a.answer = 200, answer
					if _, err := p.Execute(ctx, c.op, c.params); outcome(err) != "unknown" {
						t.Fatal(answer, err)
					}
				}
			}
			a.reads = nil
			if _, err := p.Inspect(ctx, c.op, c.params); err == nil {
				t.Fatal("accepted a target that is not there")
			}
		})
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	if a == "" || b == "" {
		return a == b
	}
	json.Unmarshal([]byte(a), &x)
	json.Unmarshal([]byte(b), &y)
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

func TestSlackAnswers(t *testing.T) {
	s, _ := newSlack("https://slack.com/api", AccountCfg{TokenFile: keyFile(t)})
	a := &app{status: 200, wantKey: "test-key", t: t, reads: map[string]string{}}
	s.http.Transport = fakeCloud(a.serve)
	ctx, p := context.Background(), map[string]string{"channel": "C0123456789"}
	for code, want := range map[string]string{"cant_archive_general": "failure", "not_in_channel": "failure", "internal_error": "unknown", "fatal_error": "unknown"} {
		a.answer = `{"ok":false,"error":"` + code + `"}`
		if _, err := s.Execute(ctx, "slack.channel.archive", p); outcome(err) != want || !strings.Contains(err.Error(), code) {
			t.Fatal(code, err)
		}
	}
	a.reads["conversations.list?limit=1"] = `{"ok":false,"error":"invalid_auth"}`
	if err := s.Check(ctx); err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Fatal(err)
	}
	a.reads["channel=C0123456789"] = `{"ok":true,"channel":{"id":"C0123456789","name":"x","is_archived":true}}`
	if _, err := s.Inspect(ctx, "slack.channel.archive", p); err == nil {
		t.Fatal("offered to archive an archived channel")
	}
}

func TestSalesforceAccount(t *testing.T) {
	for host, ok := range map[string]bool{"acme.my.salesforce.com": true, "acme--test.sandbox.my.salesforce.com": true, "login.salesforce.com": false, "acme.my.salesforce.com.evil.test": false, "evil.test/.my.salesforce.com": false, "": false} {
		if _, err := newSalesforce(AccountCfg{TokenFile: keyFile(t), Scope: host}); (err == nil) != ok {
			t.Error(host, err)
		}
	}
	s, _ := newSalesforce(AccountCfg{TokenFile: saved(t, strings.Repeat("k", 30)+":FFFFFFFFFFFFFFFF"), Scope: "acme.my.salesforce.com"})
	s.http.Transport = fakeCloud((&app{t: t}).serve)
	if _, err := s.Execute(context.Background(), "salesforce.user.deactivate", map[string]string{"user_id": "0051D000000Abcd"}); outcome(err) != "failure" {
		t.Fatal("a refused sign-in:", err)
	}
	for _, id := range []string{"005' OR Name != '", "0051D000000Abcd' "} {
		if _, err := catalog.Validate("salesforce.user.deactivate", map[string]string{"user_id": id}); err == nil {
			t.Fatal("accepted", id)
		}
	}
}
