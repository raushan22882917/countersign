package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"

	"countersign/packages/catalog"
)

// AI provider accounts and staff records: facts, the exact change, and every outcome.
func TestCompany(t *testing.T) {
	const (
		oa = "https://api.openai.com/v1/organization"
		an = "https://api.anthropic.com/v1/organizations"
		hr = "https://acme.bamboohr.com/api"
	)
	limit := an + "/spend_limits/effective?user_ids%5B%5D=user_01Ab"
	person := hr + "/v1/employees/123?fields=displayName,jobTitle,department,hireDate,employmentHistoryStatus"
	table := hr + "/v1/employees/123/tables/employmentStatus"
	accounts := map[string]AccountCfg{"openai": {TokenFile: saved(t, "sk-admin-abc")}, "anthropic": {TokenFile: saved(t, "sk-ant-admin01-abc")}, "bamboohr": {TokenFile: saved(t, "0123abcd"), Scope: "acme"}}
	reads := map[string]string{
		oa + "/projects?limit=1":                   `{}`,
		oa + "/spend_limit":                        `{"object":"organization.spend_limit","threshold_amount":10000,"currency":"USD","interval":"month"}`,
		oa + "/projects/proj_abc":                  `{"id":"proj_abc","name":"Shop","status":"active"}`,
		oa + "/projects/proj_abc/api_keys/key_abc": `{"id":"key_abc","name":"CI","redacted_value":"sk-abc...def","created_at":1711471533,"last_used_at":1711471534,"owner":{"type":"user","user":{"name":"Sam","email":"sam@acme.example"}}}`,
		oa + "/users/user-abc":                     `{"id":"user-abc","name":"Sam","email":"sam@acme.example","role":"reader"}`,
		an + "/me":                                 `{}`,
		an + "/api_keys/apikey_01Ab":               `{"id":"apikey_01Ab","name":"CI","status":"active","partial_key_hint":"sk-ant-api03-R2D...igAA","key_type":"legacy_workspace","created_at":"2026-10-30T23:58:27Z","expires_at":null}`,
		an + "/workspaces/wrkspc_01Ab":             `{"id":"wrkspc_01Ab","name":"Shop","created_at":"2026-10-30T23:58:27Z","archived_at":null}`,
		an + "/users/user_01Ab":                    `{"id":"user_01Ab","name":"Sam","email":"sam@acme.example","role":"claude_code_user"}`,
		limit:                                      `{"data":[{"scope":{"type":"user","user_id":"user_01Ab"},"actor":{"name":"Sam","email_address":"sam@acme.example"},"amount":"50000","currency":"USD","period":"monthly","source":{"type":"seat_tier"},"period_to_date_spend":"31402.5"}]}`,
		hr + "/v1/meta/fields":                     `[]`,
		person:                                     `{"id":"123","displayName":"Sam Roy","jobTitle":"Engineer","hireDate":"2024-01-02","employmentHistoryStatus":"Full-Time"}`,
		table:                                      `[{"id":"1","date":"2024-01-02","employmentStatus":"Full-Time"}]`,
	}
	ended := `[{"id":"1","date":"2024-01-02","employmentStatus":"Full-Time"},{"id":"2","date":"2027-01-31","employmentStatus":"Terminated"}]`
	for _, c := range []struct {
		op                       string
		params                   map[string]string
		fact, want, change, send string
		status                   int
		answer                   string
	}{
		{"openai.organization.spend_limit", map[string]string{"amount": "250.50"}, "Monthly limit now", "100.00 USD", "POST " + oa + "/spend_limit", `{"threshold_amount":25050,"currency":"USD","interval":"month"}`, 200, `{"threshold_amount":25050}`},
		{"openai.project.spend_limit", map[string]string{"project_id": "proj_abc", "amount": "20"}, "Monthly limit now", "none", "POST " + oa + "/projects/proj_abc/spend_limit", `{"threshold_amount":2000,"currency":"USD","interval":"month"}`, 200, `{"threshold_amount":2000}`},
		{"openai.project.archive", map[string]string{"project_id": "proj_abc"}, "Project", "Shop", "POST " + oa + "/projects/proj_abc/archive", "", 200, `{"id":"proj_abc","status":"archived"}`},
		{"openai.key.delete", map[string]string{"project_id": "proj_abc", "key_id": "key_abc"}, "Owner", "sam@acme.example", "DELETE " + oa + "/projects/proj_abc/api_keys/key_abc", "", 200, `{"id":"key_abc","deleted":true}`},
		{"openai.member.make_owner", map[string]string{"user_id": "user-abc"}, "Role now", "reader", "POST " + oa + "/users/user-abc", `{"role":"owner"}`, 200, `{"id":"user-abc","role":"owner"}`},
		{"openai.member.remove", map[string]string{"user_id": "user-abc"}, "Name", "Sam", "DELETE " + oa + "/users/user-abc", "", 200, `{"id":"user-abc","deleted":true}`},
		{"anthropic.key.disable", map[string]string{"key_id": "apikey_01Ab"}, "Kind", "workspace key", "POST " + an + "/api_keys/apikey_01Ab", `{"status":"inactive"}`, 200, `{"id":"apikey_01Ab","status":"inactive"}`},
		{"anthropic.workspace.archive", map[string]string{"workspace_id": "wrkspc_01Ab"}, "Workspace", "Shop", "POST " + an + "/workspaces/wrkspc_01Ab/archive", "", 200, `{"id":"wrkspc_01Ab","archived_at":"2026-12-31T00:00:00Z"}`},
		{"anthropic.member.remove", map[string]string{"user_id": "user_01Ab"}, "Role", "claude code user", "DELETE " + an + "/users/user_01Ab", "", 200, `{"type":"user_deleted","user_id":"user_01Ab"}`},
		{"anthropic.member.spend_limit", map[string]string{"user_id": "user_01Ab", "amount": "750"}, "Monthly limit now", "500.00 USD", "POST " + an + "/spend_limits", `{"scope":{"type":"user","user_id":"user_01Ab"},"amount":"75000"}`, 200, `{"scope":{"type":"user","user_id":"user_01Ab"},"amount":"75000"}`},
		{"bamboohr.employee.terminate", map[string]string{"employee": "123", "date": "2027-01-31"}, "Employee", "Sam Roy", "POST " + hr + "/v1_1/employees/123/tables/employmentStatus", `{"date":"2027-01-31","employmentStatus":"Terminated"}`, 200, ""},
		{"bamboohr.employee.delete", map[string]string{"employee": "123"}, "Job title", "Engineer", "DELETE " + hr + "/v1/employees/123", "", 204, ""},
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
			case *OpenAI:
				api = x.client
			case *Anthropic:
				api = x.client
			case *BambooHR:
				api = x.client
			}
			status, answer, gone, keeps, last, sent := c.status, c.answer, false, true, "", ""
			local := map[string]string{}
			api.http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
				b := []byte{}
				if q.Body != nil {
					b, _ = io.ReadAll(q.Body)
				}
				want := map[string]string{"openai": "Bearer sk-admin-abc", "bamboohr": "Basic MDEyM2FiY2Q6eA=="}[op.Provider]
				if q.Header.Get("Authorization") != want || op.Provider == "anthropic" && (q.Header.Get("x-api-key") != "sk-ant-admin01-abc" || q.Header.Get("anthropic-version") == "") {
					t.Error("wrong key", q.URL)
				}
				if q.Method == "GET" {
					at := q.URL.String()
					v, ok := local[at]
					if !ok {
						v, ok = reads[at]
					}
					if !ok || gone {
						w.WriteHeader(404)
						return
					}
					io.WriteString(w, v)
					return
				}
				last, sent = q.Method+" "+q.URL.String(), string(b)
				if status < 300 && keeps && c.op == "bamboohr.employee.terminate" {
					local[table] = ended
				}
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
			if c.op == "bamboohr.employee.terminate" { // accepted, but not in the record afterwards
				delete(local, table)
				status, keeps = 200, false
				if _, err := p.Execute(ctx, c.op, c.params); outcome(err) != "unknown" {
					t.Fatal(err)
				}
			}
			clear(local)
			// Targets that must be refused before anyone is asked.
			for at, v := range map[string]string{
				oa + "/spend_limit":            `{"threshold_amount":25050,"currency":"USD","interval":"month"}`,
				oa + "/projects/proj_abc":      `{"id":"proj_abc","name":"Shop","status":"archived"}`,
				oa + "/users/user-abc":         `{"id":"user-abc","role":"owner"}`,
				an + "/api_keys/apikey_01Ab":   `{"id":"apikey_01Ab","status":"expired"}`,
				an + "/workspaces/wrkspc_01Ab": `{"id":"wrkspc_01Ab","name":"Shop","archived_at":"2026-11-01T00:00:00Z"}`,
				an + "/users/user_01Ab":        `{"id":"user_01Ab","role":"admin"}`,
				limit:                          `{"data":[{"scope":{"user_id":"someone_else"},"amount":"1","currency":"USD","period":"monthly"}]}`,
				person:                         `{"id":"123","jobTitle":"Engineer"}`,
			} {
				if c.op == "openai.member.remove" && at == oa+"/users/user-abc" {
					continue // an owner may be removed
				}
				uses := false
				inner := api.http.Transport
				api.http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
					uses = uses || q.URL.String() == at
					inner.(fakeCloud)(w, q)
				})
				local[at] = v
				if f, err := p.Inspect(ctx, c.op, c.params); uses && err == nil {
					t.Error("accepted", at, f)
				}
				delete(local, at)
				api.http.Transport = inner
			}
			if c.op == "bamboohr.employee.terminate" {
				local[table] = ended
				if _, err := p.Inspect(ctx, c.op, c.params); err == nil {
					t.Error("accepted the same end date twice")
				}
				clear(local)
				if _, err := p.Inspect(ctx, c.op, map[string]string{"employee": "123", "date": "2027-02-30"}); err == nil {
					t.Error("accepted a date that does not exist")
				}
			}
			gone = true
			// With no limit set, OpenAI answers 404 for the organisation, which is not an error.
			if _, err := p.Inspect(ctx, c.op, c.params); (err == nil) != (c.op == "openai.organization.spend_limit") {
				t.Fatal("wrong answer for a target that is not there:", err)
			}
		})
	}
	for _, c := range []AccountCfg{{Provider: "openai", Scope: "x"}, {Provider: "anthropic", Scope: "x"}, {Provider: "bamboohr"}, {Provider: "bamboohr", Scope: "evil.test/"}, {Provider: "bamboohr", Scope: "Acme"}} {
		c.TokenFile = keyFile(t)
		if _, err := openProvider(c, t.TempDir()); err == nil {
			t.Error("accepted scope", c)
		}
	}
	if _, err := url.Parse(limit); err != nil {
		t.Fatal(err)
	}
}
