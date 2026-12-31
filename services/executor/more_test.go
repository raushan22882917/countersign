package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"countersign/packages/catalog"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// outcome names how an operation ended.
func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, errUnknown):
		return "unknown"
	}
	return "failure"
}

func TestHosts(t *testing.T) {
	gl := `{"id":7,"path_with_namespace":"acme/shop","visibility":"private","archived":false}`
	nl := `{"name":"shop","ssl_url":"https://shop.netlify.app","state":"current"}`
	hk := `{"name":"shop-test","id":"a1","team":null,"region":{"name":"eu"},"maintenance":false}`
	for _, c := range []struct {
		op                                            string
		params                                        map[string]string
		scope, read, answer, fact, want, change, send string
	}{
		{"gitlab.project.archive", map[string]string{"project_id": "7"}, "7", "https://gitlab.com/api/v4/projects/7", gl, "Project", "acme/shop", "POST https://gitlab.com/api/v4/projects/7/archive", ""},
		{"gitlab.project.delete", map[string]string{"project_id": "7"}, "7", "https://gitlab.com/api/v4/projects/7", gl, "Set to be deleted on", "none", "DELETE https://gitlab.com/api/v4/projects/7", ""},
		{"gitlab.branch.unprotect", map[string]string{"project_id": "7", "branch": "release/1.0"}, "7", "https://gitlab.com/api/v4/projects/7/protected_branches/release%2F1.0", `{"name":"release/1.0","allow_force_push":false}`, "Force push allowed", "no", "DELETE https://gitlab.com/api/v4/projects/7/protected_branches/release%2F1.0", ""},
		{"netlify.site.disable", map[string]string{"site_id": guid}, guid, "https://api.netlify.com/api/v1/sites/" + guid, nl, "State", "current", "PUT https://api.netlify.com/api/v1/sites/" + guid + "/disable?reason=Approved%20in%20Countersign", ""},
		{"netlify.site.delete", map[string]string{"site_id": guid}, guid, "https://api.netlify.com/api/v1/sites/" + guid, nl, "Name", "shop", "DELETE https://api.netlify.com/api/v1/sites/" + guid, ""},
		{"heroku.app.maintenance", map[string]string{"app": "shop-test"}, "", "https://api.heroku.com/apps/shop-test", hk, "Region", "eu", "PATCH https://api.heroku.com/apps/shop-test", `{"maintenance":true}`},
		{"heroku.app.delete", map[string]string{"app": "shop-test"}, "", "https://api.heroku.com/apps/shop-test/addons", hk, "Contains", "1: postgresql-curly-1 (heroku-postgresql)", "DELETE https://api.heroku.com/apps/shop-test", ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			op, err := catalog.Validate(c.op, c.params)
			if err != nil {
				t.Fatal(err)
			}
			p, err := openProvider(AccountCfg{Provider: op.Provider, TokenFile: keyFile(t), Scope: c.scope}, "")
			if err != nil {
				t.Fatal(err)
			}
			r := p.(*REST)
			status, answer, addons, last, sent := 200, c.answer, `[{"name":"postgresql-curly-1","addon_service":{"name":"heroku-postgresql"}}]`, "", ""
			r.http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
				if q.Header.Get("Authorization") != "Bearer test-key" || op.Provider == "heroku" && !strings.Contains(q.Header.Get("Accept"), "version=3") {
					t.Error("wrong headers for", q.URL)
				}
				b := []byte{}
				if q.Body != nil {
					b, _ = io.ReadAll(q.Body)
				}
				last, sent = q.Method+" "+q.URL.String(), string(b)
				if strings.HasSuffix(q.URL.Path, "/addons") {
					io.WriteString(w, addons)
					return
				}
				if q.Method != "GET" {
					w.WriteHeader(status)
				}
				io.WriteString(w, answer)
			})
			ctx := context.Background()
			if err := r.Check(ctx); err != nil || strings.Contains(last, "{") {
				t.Fatal(last, err)
			}
			f, err := r.Inspect(ctx, c.op, c.params)
			if err != nil || last != "GET "+c.read || f[c.fact] != c.want {
				t.Fatal(last, f, err)
			}
			if _, err := r.Execute(ctx, c.op, c.params); err != nil || last != c.change || sent != c.send {
				t.Fatal(last, sent, err)
			}
			for s, want := range map[int]string{403: "failure", 422: "failure", 502: "unknown"} {
				status = s
				if _, err := r.Execute(ctx, c.op, c.params); outcome(err) != want {
					t.Fatal(s, err)
				}
			}
			addons = `{}`
			if _, err := r.Inspect(ctx, c.op, c.params); (err == nil) != (c.fact != "Contains") {
				t.Fatal("add-ons that cannot be read:", err)
			}
			if c.scope != "" {
				other := map[string]string{"branch": "main", "project_id": "8", "site_id": strings.Replace(guid, "0", "1", 1)}
				last = ""
				if _, err := r.Execute(ctx, c.op, other); err == nil || last != "" {
					t.Fatal("touched something else")
				}
			}
		})
	}
}

func TestTerraform(t *testing.T) {
	run, ws := "run-CZcmD7eagjhyX0vN", "ws-6jrRyVDv1J8zQMB5"
	confirmable, planned, locked, status := "true", "finished", "false", 202
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			switch r.URL.Path {
			case "/account/details":
				io.WriteString(w, `{"data":{}}`)
			case "/runs/" + run:
				io.WriteString(w, `{"data":{"id":"`+run+`","attributes":{"status":"planned","message":"Resize","is-destroy":false,"actions":{"is-confirmable":`+confirmable+`}},"relationships":{"plan":{"data":{"id":"plan-1"}},"workspace":{"data":{"id":"`+ws+`"}}}}}`)
			case "/plans/plan-1":
				io.WriteString(w, `{"data":{"attributes":{"status":"`+planned+`","resource-additions":0,"resource-changes":1,"resource-destructions":4}}}`)
			case "/workspaces/" + ws:
				io.WriteString(w, `{"data":{"id":"`+ws+`","attributes":{"name":"shop","locked":`+locked+`,"resource-count":9},"relationships":{"organization":{"data":{"id":"acme"}}}}}`)
			default:
				w.WriteHeader(404)
			}
			return
		}
		last = r.Method + " " + r.URL.Path
		w.WriteHeader(status)
		if strings.HasSuffix(r.URL.Path, "/lock") {
			io.WriteString(w, `{"data":{"id":"`+ws+`","attributes":{"name":"shop","locked":`+locked+`}}}`)
		}
	}))
	defer srv.Close()
	x, err := newTerraform(srv.URL, AccountCfg{TokenFile: keyFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, p, q := context.Background(), map[string]string{"run_id": run}, map[string]string{"workspace_id": ws}
	if err := x.Check(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := x.Inspect(ctx, "terraform.run.apply", p)
	if err != nil || f["Destroys"] != "4" || f["Adds"] != "0" || f["Workspace"] != "shop" || !strings.HasSuffix(f["Read the plan at"], "/acme/workspaces/shop/runs/"+run) {
		t.Fatal(f, err)
	}
	for _, c := range []struct {
		op, change string
		params     map[string]string
	}{{"terraform.run.apply", "POST /runs/" + run + "/actions/apply", p}, {"terraform.workspace.delete", "POST /workspaces/" + ws + "/actions/safe-delete", q}} {
		for s, want := range map[int]string{202: "ok", 409: "failure", 500: "unknown"} {
			status = s
			if _, err := x.Execute(ctx, c.op, c.params); outcome(err) != want || last != c.change {
				t.Fatal(c.op, s, last, err)
			}
		}
	}
	planned = "running"
	if _, err := x.Inspect(ctx, "terraform.run.apply", p); err == nil {
		t.Fatal("accepted a run without a finished plan")
	}
	confirmable = "false"
	if _, err := x.Inspect(ctx, "terraform.run.apply", p); err == nil || !strings.Contains(err.Error(), "not waiting") {
		t.Fatal(err)
	}
	status = 200
	if _, err := x.Execute(ctx, "terraform.workspace.lock", q); outcome(err) != "unknown" {
		t.Fatal("an unconfirmed lock:", err)
	}
	locked = "true"
	if _, err := x.Execute(ctx, "terraform.workspace.lock", q); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Inspect(ctx, "terraform.workspace.lock", q); err == nil {
		t.Fatal("offered to lock a locked workspace")
	}
	if f, err := x.Inspect(ctx, "terraform.workspace.delete", q); err != nil || f["Things it manages"] != "9" {
		t.Fatal(f, err)
	}
}

func TestKubernetes(t *testing.T) {
	status, forbidden, replicas, now := 200, false, "3", "0"
	var last, kind string
	var sent map[string]any
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cluster-token" {
			w.WriteHeader(401)
			return
		}
		if r.Method == "GET" {
			switch {
			case forbidden && strings.HasSuffix(r.URL.Path, "claims"):
				w.WriteHeader(403)
			case strings.HasSuffix(r.URL.Path, "/persistentvolumeclaims"):
				io.WriteString(w, `{"metadata":{"continue":"x"},"items":[{"metadata":{"name":"db-data"}}]}`)
			case strings.HasSuffix(r.URL.Path, "/deployments"), strings.HasSuffix(r.URL.Path, "/statefulsets"), strings.HasSuffix(r.URL.Path, "/services"):
				io.WriteString(w, `{"items":[]}`)
			default:
				io.WriteString(w, `{"metadata":{"name":"web","uid":"u-1"},"spec":{"replicas":`+replicas+`,"template":{"spec":{"containers":[{"image":"shop:2.1"}]}}}}`)
			}
			return
		}
		sent = nil
		json.NewDecoder(r.Body).Decode(&sent)
		last, kind = r.Method+" "+r.URL.Path, r.Header.Get("Content-Type")
		w.WriteHeader(status)
		io.WriteString(w, `{"metadata":{"name":"web","uid":"u-1"},"spec":{"replicas":`+now+`}}`)
	}))
	defer srv.Close()
	b64 := base64.StdEncoding.EncodeToString
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	key := func(server string, ca []byte) string {
		b, _ := json.Marshal(map[string]string{"server": server, "ca": b64(ca), "token": b64([]byte("cluster-token"))})
		return saved(t, string(b))
	}
	k, _ := newKubernetes(AccountCfg{TokenFile: key(srv.URL, ca)})
	ctx, p, n := context.Background(), map[string]string{"namespace": "shop", "deployment": "web"}, map[string]string{"namespace": "shop"}
	if err := k.Check(ctx); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{key(strings.Replace(srv.URL, "https", "http", 1), ca), key(srv.URL, []byte("x")), saved(t, "{}")} {
		if (&Kubernetes{file}).Check(ctx) == nil {
			t.Fatal("accepted a bad key file")
		}
	}
	f, err := k.Inspect(ctx, "kubernetes.deployment.stop", p)
	if err != nil || f["Copies"] != "3" || f["Image"] != "shop:2.1" || f["Object ID"] != "u-1" {
		t.Fatal(f, err)
	}
	if _, err := k.Execute(ctx, "kubernetes.deployment.stop", p); err != nil || last != "PATCH /apis/apps/v1/namespaces/shop/deployments/web" || kind != "application/merge-patch+json" ||
		sent["spec"].(map[string]any)["replicas"] != 0.0 || sent["metadata"].(map[string]any)["uid"] != "u-1" {
		t.Fatal(last, kind, sent, err)
	}
	now = "3"
	if _, err := k.Execute(ctx, "kubernetes.deployment.stop", p); outcome(err) != "unknown" {
		t.Fatal("an unconfirmed stop:", err)
	}
	if f, err = k.Inspect(ctx, "kubernetes.namespace.delete", n); err != nil || f["Stored data"] != "more than 1: db-data" || f["Deployments"] != "none" {
		t.Fatal(f, err)
	}
	for op, c := range map[string]struct {
		params map[string]string
		change string
	}{"kubernetes.namespace.delete": {n, "DELETE /api/v1/namespaces/shop"}, "kubernetes.deployment.delete": {p, "DELETE /apis/apps/v1/namespaces/shop/deployments/web"}} {
		for s, want := range map[int]string{200: "ok", 409: "failure", 500: "unknown"} {
			status = s
			if _, err := k.Execute(ctx, op, c.params); outcome(err) != want || last != c.change || sent["preconditions"].(map[string]any)["uid"] != "u-1" {
				t.Fatal(op, s, last, sent, err)
			}
		}
	}
	forbidden = true
	if _, err := k.Inspect(ctx, "kubernetes.namespace.delete", n); err == nil {
		t.Fatal("hid stored data that could not be listed")
	}
	last = ""
	for _, name := range []string{"default", "kube-system"} {
		if _, err := k.Execute(ctx, "kubernetes.namespace.delete", map[string]string{"namespace": name}); err == nil || last != "" {
			t.Fatal("deleted", name)
		}
	}
	replicas = "0"
	if _, err := k.Inspect(ctx, "kubernetes.deployment.stop", p); err == nil {
		t.Fatal("offered to stop a stopped deployment")
	}
}

func TestMongoAddresses(t *testing.T) {
	for a, ok := range map[string]bool{"mongodb://u:p@db.example.com/app?tls=true": true, "mongodb://u:p@127.0.0.1:27017/app": true, "mongodb://u:p@db.example.com/app": false,
		"mongodb://u:p@db.example.com/?tls=true": false, "mongodb://u:p@localhost,db.example.com/app": false, "postgres://u:p@h/app": false, "mongodb://u:se%zzcret@h/app": false} {
		if _, _, err := mongoConfig(a); (err == nil) != ok || err != nil && strings.Contains(err.Error(), "se%") {
			t.Error(a, err)
		}
	}
}

// Runs against a throwaway MongoDB when TEST_MONGO_URL names a database.
func TestMongo(t *testing.T) {
	a := os.Getenv("TEST_MONGO_URL")
	if a == "" {
		t.Skip("TEST_MONGO_URL is not set")
	}
	ctx := context.Background()
	m := &Mongo{saved(t, a)}
	if err := m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	setup := func(do func(*mongo.Database) error) {
		if err := m.open(ctx, func(db *mongo.Database, _ []string) error { return do(db) }); err != nil {
			t.Fatal(err)
		}
	}
	list := func(db *mongo.Database) (err error) {
		names, err = db.ListCollectionNames(ctx, bson.D{{Key: "type", Value: "collection"}})
		return
	}
	setup(func(db *mongo.Database) error {
		if _, err := db.Collection("orders").InsertMany(ctx, []any{bson.D{{Key: "n", Value: 1}}, bson.D{{Key: "n", Value: 2}}}); err != nil {
			return err
		}
		if _, err := db.Collection("keep").InsertOne(ctx, bson.D{{Key: "n", Value: 1}}); err != nil {
			return err
		}
		return db.CreateView(ctx, "recent", "orders", mongo.Pipeline{})
	})
	op, p := "mongodb.collection.drop", map[string]string{"collection": "orders"}
	f, err := m.Inspect(ctx, op, p)
	if err != nil || f["Views that use it"] != "recent" || f["Indexes"] != "1" || f["Size"] != "under 1 MB" || len(f["Collection ID"]) != 32 {
		t.Fatal(f, err)
	}
	if _, err := m.Inspect(ctx, op, map[string]string{"collection": "recent"}); err == nil {
		t.Fatal("accepted a view")
	}
	if ro := os.Getenv("TEST_MONGO_READER_URL"); ro != "" {
		if _, err := (&Mongo{saved(t, ro)}).Execute(ctx, op, p); outcome(err) != "failure" || !strings.Contains(err.Error(), "MongoDB refused") {
			t.Fatal("a login that may only read:", err)
		}
	}
	do := m
	if a := os.Getenv("TEST_MONGO_GUIDE_URL"); a != "" { // a login with only the role from the guide
		do = &Mongo{saved(t, a)}
		if _, err := do.Inspect(ctx, op, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := do.Execute(ctx, op, p); err != nil {
		t.Fatal(err)
	}
	if setup(list); slices.Contains(names, "orders") || !slices.Contains(names, "keep") {
		t.Fatal(names)
	}
	if _, err := m.Inspect(ctx, op, p); err == nil {
		t.Fatal("the collection is still there")
	}
}
