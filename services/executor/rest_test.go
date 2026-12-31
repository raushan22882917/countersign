package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"countersign/packages/catalog"
)

const zone, project = "0123456789abcdef0123456789abcdef", "abcdefghijklmnopqrst"

func keyFile(t *testing.T) string {
	f := filepath.Join(t.TempDir(), "key")
	os.WriteFile(f, []byte("test-key\n"), 0o600)
	return f
}

// Every operation in the catalog must be implemented by its provider, and the
// other way round.
func TestCatalogMatchesProviders(t *testing.T) {
	have := map[string]bool{"railway.service.delete": true, "stripe.payment.refund": true, "stripe.subscription.cancel_later": true, "stripe.subscription.cancel_now": true, "stripe.customer.delete": true,
		"postgres.table.truncate": true, "postgres.table.drop": true, "mysql.table.truncate": true, "mysql.table.drop": true}
	for name, s := range services {
		for op := range s.ops {
			have[op] = true
			if catalog.All[op].Provider != name {
				t.Error(op, "is not in the catalog for", name)
			}
		}
	}
	for op, c := range catalog.All {
		example := map[string]string{}
		for _, p := range c.Parameters {
			example[p.Name] = p.Example
		}
		if _, err := catalog.Validate(op, example); err != nil {
			t.Error(op, "has an example that is not valid:", err)
		}
		own := map[string]bool{"sandbox": true, "github": true, "aws": true, "kubernetes": true, "mongodb": true, "terraform": true, "slackworkspace": true, "notion": true, "salesforce": true, "razorpay": true, "paypal": true, "okta": true, "entra": true, "googleworkspace": true, "dockerhub": true, "zohobooks": true, "xero": true, "quickbooks": true, "canva": true, "openai": true, "anthropic": true, "bamboohr": true}
		if !own[c.Provider] && !have[op] {
			t.Error(op, "is not implemented")
		}
	}
}

func TestRESTProviders(t *testing.T) {
	uuid := "9cc10173-e9ea-4176-9dbc-a4cee4c4ff30"
	drop := `{"droplet":{"name":"web-1","status":"active","region":{"slug":"blr1"},"size_slug":"s-1vcpu","created_at":"2026-01-02"}}`
	render := `{"name":"api","type":"web_service","suspended":"not_suspended","ownerId":"tea-1","createdAt":"2026-01-02"}`
	for _, c := range []struct{ op, param, value, scope, read, answer, fact, want, change, body string }{
		{"digitalocean.droplet.shutdown", "droplet_id", "42", "", "/v2/droplets/42", drop, "Region", "blr1", "POST /v2/droplets/42/actions", `{"type":"shutdown"}`},
		{"digitalocean.droplet.delete", "droplet_id", "42", "", "/v2/droplets/42", drop, "Name", "web-1", "DELETE /v2/droplets/42", ""},
		{"digitalocean.database.delete", "database_id", uuid, "", "/v2/databases/" + uuid, `{"database":{"name":"orders","engine":"pg","version":"17"}}`, "Engine", "pg", "DELETE /v2/databases/" + uuid, ""},
		{"vercel.project.pause", "project_id", "prj_abcdefgh", "", "/v9/projects/prj_abcdefgh", `{"name":"shop","accountId":"team_1","framework":null,"paused":false}`, "Framework", "none", "POST /v1/projects/prj_abcdefgh/pause", ""},
		{"vercel.project.delete", "project_id", "prj_abcdefgh", "", "/v9/projects/prj_abcdefgh", `{"name":"shop","accountId":"team_1"}`, "Owner ID", "team_1", "DELETE /v9/projects/prj_abcdefgh", ""},
		{"supabase.project.delete", "ref", project, project, "/v1/projects/" + project, `{"name":"app","region":"ap-south-1"}`, "Region", "ap-south-1", "DELETE /v1/projects/" + project, ""},
		{"render.service.suspend", "service_id", "srv-abcdefghij", "", "/services/srv-abcdefghij", render, "Kind", "web_service", "POST /services/srv-abcdefghij/suspend", ""},
		{"render.service.delete", "service_id", "srv-abcdefghij", "", "/services/srv-abcdefghij", render, "Workspace ID", "tea-1", "DELETE /services/srv-abcdefghij", ""},
		{"render.postgres.delete", "postgres_id", "dpg-abcdefghij-a", "", "/postgres/dpg-abcdefghij-a", `{"name":"main","owner":{"name":"Acme"},"plan":"basic"}`, "Workspace", "Acme", "DELETE /postgres/dpg-abcdefghij-a", ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			status, answer := 200, c.answer
			var last, body string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				last, body = r.Method+" "+r.URL.Path, string(b)
				if r.Header.Get("Authorization") != "Bearer test-key" {
					w.WriteHeader(401)
					return
				}
				if r.Method != "GET" {
					w.WriteHeader(status)
				}
				io.WriteString(w, answer)
			}))
			defer srv.Close()
			params := map[string]string{c.param: c.value}
			op, err := catalog.Validate(c.op, params)
			if err != nil {
				t.Fatal(err)
			}
			r, err := newREST(services[op.Provider], AccountCfg{TokenFile: keyFile(t), Scope: c.scope})
			if err != nil {
				t.Fatal(err)
			}
			r.base = srv.URL
			ctx := context.Background()
			if err := r.Check(ctx); err != nil || strings.Contains(last, "{") {
				t.Fatal(last, err)
			}
			f, err := r.Inspect(ctx, c.op, params)
			if err != nil || last != "GET "+c.read || f[c.fact] != c.want {
				t.Fatal(last, f, err)
			}
			if done, err := r.Execute(ctx, c.op, params); err != nil || done == "" || last != c.change || body != c.body {
				t.Fatal(last, body, err)
			}
			status = 403
			if _, err := r.Execute(ctx, c.op, params); err == nil || errors.Is(err, errUnknown) {
				t.Fatal("a refusal must be a failure, got", err)
			}
			status = 502
			if _, err := r.Execute(ctx, c.op, params); !errors.Is(err, errUnknown) {
				t.Fatal("a server error must be unknown, got", err)
			}
			status, answer = 200, `{"unexpected":true}`
			if f, err := r.Inspect(ctx, c.op, params); err == nil {
				t.Fatal("accepted an answer without a name", f)
			}
			srv.Close()
			if _, err := r.Execute(ctx, c.op, params); !errors.Is(err, errUnknown) {
				t.Fatal("no answer must be unknown, got", err)
			}
		})
	}
	if _, err := newREST(services["cloudflare"], AccountCfg{TokenFile: "x"}); err == nil {
		t.Fatal("Cloudflare needs a zone")
	}
	if _, err := newREST(services["vercel"], AccountCfg{}); err == nil {
		t.Fatal("a key file is needed")
	}
	r, _ := newREST(services["supabase"], AccountCfg{TokenFile: "x", Scope: project})
	if _, err := r.Execute(context.Background(), "supabase.project.delete", map[string]string{"ref": "zzzzzzzzzzzzzzzzzzzz"}); err == nil || errors.Is(err, errUnknown) {
		t.Fatal("touched another project:", err)
	}
}

func TestRailway(t *testing.T) {
	id, env, answer := "5e2a1c9d-3b7f-4d61-8a0e-2f9b6c4d7e10", "env-1", `{"data":{"serviceDelete":true}}`
	var vars map[string]any
	deletes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query     string
			Variables map[string]any
		}
		json.NewDecoder(r.Body).Decode(&in)
		switch {
		case r.Header.Get("Project-Access-Token") != "test-key" || r.Header.Get("Authorization") != "":
			io.WriteString(w, `{"errors":[{"message":"Project Token not found"}],"data":null}`)
		case strings.Contains(in.Query, "projectToken"):
			io.WriteString(w, `{"data":{"projectToken":{"projectId":"p-1","environmentId":"`+env+`","project":{"name":"shop"},"environment":{"name":"staging"}}}}`)
		case strings.Contains(in.Query, "serviceInstance"):
			io.WriteString(w, `{"data":{"serviceInstance":{"serviceName":"api","serviceId":"`+id+`","environmentId":"env-1","createdAt":"2026-01-02"}}}`)
		default:
			deletes, vars = deletes+1, in.Variables
			io.WriteString(w, answer)
		}
	}))
	defer srv.Close()
	r, ctx, p := newRailway(srv.URL, keyFile(t)), context.Background(), map[string]string{"service_id": id}
	f, err := r.Inspect(ctx, "railway.service.delete", p)
	if err != nil || f["Name"] != "api" || f["Environment"] != "staging" {
		t.Fatal(f, err)
	}
	if _, err := r.Execute(ctx, "railway.service.delete", p); err != nil || vars["e"] != "env-1" || vars["s"] != id {
		t.Fatal(vars, err)
	}
	for _, answer = range []string{`{"errors":[{"message":"Not Authorized"}],"data":null}`, `{"data":{"serviceDelete":false}}`, `nonsense`} {
		if _, err := r.Execute(ctx, "railway.service.delete", p); !errors.Is(err, errUnknown) {
			t.Fatal("must be unknown:", answer, err)
		}
	}
	n := deletes
	if env = ""; true {
		if _, err := r.Execute(ctx, "railway.service.delete", p); err == nil || deletes != n {
			t.Fatal("deleted without knowing the environment")
		}
	}
	os.WriteFile(r.tokenFile, []byte("wrong"), 0o600)
	if err := r.Check(ctx); err == nil || !strings.Contains(err.Error(), "Project Token not found") {
		t.Fatal(err)
	}
}

func TestCloudflare(t *testing.T) {
	rec := `{"id":"rec-1","name":"old.example.com","type":"A","content":"203.0.113.7","proxied":true,"ttl":300}`
	list, answer := "["+rec+"]", `{"success":true,"result":{"id":"rec-1"}}`
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			deleted = append(deleted, r.URL.Path)
			io.WriteString(w, answer)
			return
		}
		if q := r.URL.Query(); q.Get("per_page") != "1" && (q.Get("name.exact") != "old.example.com" || q.Get("type") != "A") {
			t.Error("wrong search:", r.URL)
		}
		io.WriteString(w, `{"success":true,"result":`+list+`}`)
	}))
	defer srv.Close()
	r, err := newREST(services["cloudflare"], AccountCfg{TokenFile: keyFile(t), Scope: zone})
	if err != nil {
		t.Fatal(err)
	}
	r.base = srv.URL
	ctx, op, p := context.Background(), "cloudflare.dns_record.delete", map[string]string{"name": "old.example.com", "type": "A"}
	if err := r.Check(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := r.Inspect(ctx, op, p)
	if err != nil || f["Points to"] != "203.0.113.7" || f["TTL"] != "300" || f["Proxied"] != "yes" || f["Record ID"] != "rec-1" {
		t.Fatal(f, err)
	}
	if _, err := r.Execute(ctx, op, p); err != nil || len(deleted) != 1 || deleted[0] != "/zones/"+zone+"/dns_records/rec-1" {
		t.Fatal(deleted, err)
	}
	for _, list = range []string{"[]", "[" + rec + "," + rec + "]", "null", strings.ReplaceAll("["+rec+"]", "old.", "www.")} {
		if _, err := r.Inspect(ctx, op, p); err == nil {
			t.Fatal("accepted", list)
		}
		if _, err := r.Execute(ctx, op, p); err == nil || len(deleted) != 1 {
			t.Fatal("deleted after", list)
		}
	}
	list, answer = "["+rec+"]", `{"success":false,"result":null}`
	if _, err := r.Execute(ctx, op, p); !errors.Is(err, errUnknown) {
		t.Fatal("an unconfirmed deletion must be unknown:", err)
	}
	for _, bad := range []string{"a.com&type=NS", "a..com", "com", "a.com/", "a.com\n"} {
		if _, err := catalog.Validate(op, map[string]string{"name": bad, "type": "A"}); err == nil {
			t.Fatal("accepted the name", bad)
		}
	}
}
