package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"countersign/packages/catalog"

	"github.com/jackc/pgx/v5"
)

// fakeCloud answers for every host, so no request leaves this machine.
type fakeCloud func(w http.ResponseWriter, r *http.Request)

func (f fakeCloud) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w, r)
	return w.Result(), nil
}

func saved(t *testing.T, text string) string {
	f := keyFile(t)
	os.WriteFile(f, []byte(text), 0o600)
	return f
}

const guid = "0f47b100-583c-48e3-a4c0-aefc2c9bbcc1"

func TestClouds(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	google, _ := json.Marshal(map[string]string{"private_key_id": "k1", "client_email": "c@p.iam", "token_uri": "https://evil.example/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	azure := guid + ":" + guid + ":se~cr.et"
	vm := "https://compute.googleapis.com/compute/v1/projects/shop-test/zones/asia-south1-a/instances/web"
	gvm := `{"name":"web","id":"42","status":"RUNNING","machineType":"https://www.googleapis.com/compute/v1/projects/p/zones/z/machineTypes/e2-micro"}`
	avm := "https://management.azure.com/subscriptions/" + guid + "/resourceGroups/shop/providers/Microsoft.Compute/virtualMachines/web"
	avmBody := `{"name":"web","location":"westus","properties":{"vmId":"v1","hardwareProfile":{"vmSize":"B1s"}}}`
	group := "https://management.azure.com/subscriptions/" + guid + "/resourcegroups/shop"
	list := `{"name":"shop","location":"westus","value":[{"name":"web","type":"Microsoft.Compute/virtualMachines"},{"name":"db","type":"Microsoft.Sql/servers"}]}`
	sites := "https://firebasehosting.googleapis.com/v1beta1/"
	fs := "https://firestore.googleapis.com/v1/projects/shop-test/databases/%28default%29"
	at := map[string]string{"zone": "asia-south1-a", "instance": "web"}
	az := map[string]string{"resource_group": "shop", "vm": "web"}
	for _, c := range []struct {
		op                                     string
		params                                 map[string]string
		read, answer, fact, want, change, send string
	}{
		{"googlecloud.vm.stop", at, vm, gvm, "Size", "e2-micro", "POST " + vm + "/stop", ""},
		{"googlecloud.vm.delete", at, vm, gvm, "VM ID", "42", "DELETE " + vm, ""},
		{"googlecloud.sql.delete", map[string]string{"instance": "orders"}, "https://sqladmin.googleapis.com/v1/projects/shop-test/instances/orders", `{"name":"orders","databaseVersion":"POSTGRES_17","settings":{"tier":"db-f1"}}`, "Size", "db-f1", "DELETE https://sqladmin.googleapis.com/v1/projects/shop-test/instances/orders", ""},
		{"firebase.hosting.disable", map[string]string{"site": "shop"}, sites + "projects/shop-test/sites/shop", `{"name":"projects/shop-test/sites/shop","defaultUrl":"https://shop.web.app"}`, "Address", "https://shop.web.app", "POST " + sites + "sites/shop/releases", `{"type":"SITE_DISABLE"}`},
		{"firebase.firestore.delete", map[string]string{"database": "(default)"}, fs, `{"name":"projects/shop-test/databases/(default)","uid":"u1"}`, "Database ID", "u1", "DELETE " + fs, ""},
		{"azure.vm.deallocate", az, avm + azureVMVersion, avmBody, "Size", "B1s", "POST " + avm + "/deallocate" + azureVMVersion, ""},
		{"azure.vm.delete", az, avm + azureVMVersion, avmBody, "VM ID", "v1", "DELETE " + avm + azureVMVersion, ""},
		{"azure.resource_group.delete", map[string]string{"resource_group": "shop"}, "", list, "Contains", "2: db (servers), web (virtualMachines)", "DELETE " + group + "?api-version=2021-04-01", ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			op, err := catalog.Validate(c.op, c.params)
			if err != nil {
				t.Fatal(err)
			}
			status, answer, tokens, last, sent := 200, c.answer, 0, "", ""
			down := false
			cfg := AccountCfg{Provider: op.Provider, TokenFile: saved(t, string(google)), Scope: "shop-test"}
			if op.Provider == "azure" {
				cfg.TokenFile, cfg.Scope = saved(t, azure), guid
			}
			p, err := openProvider(cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			r := p.(*REST)
			r.http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
				b := []byte{}
				if q.Body != nil {
					b, _ = io.ReadAll(q.Body)
				}
				switch q.URL.Host + q.URL.Path {
				case "oauth2.googleapis.com/token":
					q.Body = io.NopCloser(strings.NewReader(string(b)))
					q.ParseForm()
					part := strings.Split(q.PostForm.Get("assertion"), ".")
					sig, _ := base64.RawURLEncoding.DecodeString(part[2])
					sum := sha256.Sum256([]byte(part[0] + "." + part[1]))
					if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
						t.Error("bad signature")
					}
				case "login.microsoftonline.com/" + guid + "/oauth2/v2.0/token":
					if !strings.Contains(string(b), "client_secret=se~cr.et") {
						t.Error("wrong sign-in", string(b))
					}
				default:
					if q.Header.Get("Authorization") != "Bearer short" {
						t.Error("not signed in for", q.URL)
					}
					last, sent = q.Method+" "+q.URL.String(), string(b)
					if q.Method != "GET" {
						w.WriteHeader(status)
					}
					io.WriteString(w, answer)
					return
				}
				tokens++
				if down {
					w.WriteHeader(401)
					io.WriteString(w, `{"error":"invalid_grant"}`)
					return
				}
				io.WriteString(w, `{"access_token":"short","expires_in":3600}`)
			})
			ctx := context.Background()
			if err := r.Check(ctx); err != nil || strings.Contains(last, "{") {
				t.Fatal(last, err)
			}
			f, err := r.Inspect(ctx, c.op, c.params)
			if err != nil || f[c.fact] != c.want || c.read != "" && last != "GET "+c.read {
				t.Fatal(last, f, err)
			}
			if done, err := r.Execute(ctx, c.op, c.params); err != nil || done == "" || last != c.change || sent != c.send {
				t.Fatal(last, sent, err)
			}
			if tokens != 1 {
				t.Fatal("signed in", tokens, "times")
			}
			for s, unknown := range map[int]bool{403: false, 409: false, 500: true, 503: true} {
				status = s
				if _, err := r.Execute(ctx, c.op, c.params); err == nil || errors.Is(err, errUnknown) != unknown {
					t.Fatal(s, err)
				}
			}
			status, answer = 200, `{}`
			if f, err := r.Inspect(ctx, c.op, c.params); err == nil {
				t.Fatal("accepted an empty answer", f)
			}
			// A refused sign-in happens before the change, so it is a plain failure.
			down = true
			r.auth = services[op.Provider].auth(r.http)
			if _, err := r.Execute(ctx, c.op, c.params); err == nil || errors.Is(err, errUnknown) || !strings.Contains(err.Error(), "invalid_grant") {
				t.Fatal(err)
			}
		})
	}
	for _, bad := range []AccountCfg{{Provider: "googlecloud", TokenFile: "x"}, {Provider: "azure", TokenFile: "x", Scope: "shop"}, {Provider: "firebase", TokenFile: "x", Scope: "a/b/c/d/e"}, {Provider: "stripe"}, {Provider: "postgres"}} {
		if _, err := openProvider(bad, ""); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestStripe(t *testing.T) {
	for _, c := range []struct {
		amount, currency string
		n                int64
		shown            string
	}{{"12.5", "usd", 1250, "12.50 USD"}, {"500", "jpy", 500, "500 JPY"}, {"1.234", "kwd", 1234, "1.234 KWD"}, {"0.05", "inr", 5, "0.05 INR"}, {"5", "isk", 500, "5.00 ISK"},
		{"1.5", "jpy", 0, ""}, {"1.234", "usd", 0, ""}, {"0", "usd", 0, ""}, {"0.00", "usd", 0, ""}} {
		n, err := units(c.amount, c.currency)
		if n != c.n || (err == nil) != (c.n > 0) || err == nil && money(n, c.currency) != c.shown {
			t.Error(c, n, err)
		}
	}
	status, answer := 200, ""
	var last, sent, kind string
	pay := `{"id":"pi_1234567890","status":"succeeded","livemode":true,"currency":"usd","amount_received":2000,"customer":"cus_1","latest_charge":{"id":"ch_1","amount_refunded":500}}`
	sub := `{"id":"sub_1234567890","status":"active","customer":"cus_1","created":1767225600,"items":{"data":[{"quantity":2,"current_period_end":1769904000,"price":{"unit_amount":999,"currency":"usd"}}]}}`
	read := pay
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Stripe-Version") == "" {
			t.Error("wrong headers")
		}
		if r.Method == "GET" {
			if strings.HasPrefix(r.URL.Path, "/v1/subscriptions") && r.URL.Query().Get("customer") != "" {
				io.WriteString(w, `{"data":[{"id":"a"},{"id":"b"}],"has_more":false}`)
				return
			}
			io.WriteString(w, read)
			return
		}
		b, _ := io.ReadAll(r.Body)
		last, sent, kind = r.Method+" "+r.URL.Path, string(b), r.Header.Get("Content-Type")
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	s, err := newStripe(srv.URL, AccountCfg{TokenFile: keyFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	p := map[string]string{"payment": "pi_1234567890", "amount": "12.50"}
	f, err := s.Inspect(ctx, "stripe.payment.refund", p)
	if err != nil || f["Refund"] != "12.50 USD" || f["Paid"] != "20.00 USD" || f["Already refunded"] != "5.00 USD" || !strings.HasPrefix(f["Mode"], "Live") {
		t.Fatal(f, err)
	}
	for body, want := range map[string]string{`{"status":"succeeded"}`: "ok", `{"status":"pending"}`: "ok", `{"status":"failed"}`: "failure", `{}`: "unknown", `x`: "unknown"} {
		answer = body
		_, err := s.Execute(ctx, "stripe.payment.refund", p)
		got := "ok"
		if errors.Is(err, errUnknown) {
			got = "unknown"
		} else if err != nil {
			got = "failure"
		}
		if got != want || last != "POST /v1/refunds" || sent != "amount=1250&payment_intent=pi_1234567890" || kind != "application/x-www-form-urlencoded" {
			t.Fatal(body, got, last, sent, kind)
		}
	}
	last = ""
	for _, amount := range []string{"15.01", "1.234"} {
		p["amount"] = amount
		if _, err := s.Execute(ctx, "stripe.payment.refund", p); err == nil || last != "" {
			t.Fatal("refunded", amount)
		}
	}
	read = strings.Replace(pay, "succeeded", "processing", 1)
	if _, err := s.Inspect(ctx, "stripe.payment.refund", map[string]string{"payment": "pi_1234567890", "amount": "1"}); err == nil {
		t.Fatal("accepted an unpaid payment")
	}

	read = sub
	p = map[string]string{"subscription": "sub_1234567890"}
	f, err = s.Inspect(ctx, "stripe.subscription.cancel_now", p)
	if err != nil || f["Price"] != "2 × 9.99 USD" || f["Paid period ends"] != "2026-02-01" {
		t.Fatal(f, err)
	}
	for op, c := range map[string][3]string{"stripe.subscription.cancel_now": {`{"status":"canceled"}`, "DELETE", ""}, "stripe.subscription.cancel_later": {`{"cancel_at_period_end":true}`, "POST", "cancel_at_period_end=true"}} {
		answer = c[0]
		if _, err := s.Execute(ctx, op, p); err != nil || last != c[1]+" /v1/subscriptions/sub_1234567890" || sent != c[2] {
			t.Fatal(op, last, sent, err)
		}
		answer = `{"status":"active"}`
		if _, err := s.Execute(ctx, op, p); !errors.Is(err, errUnknown) {
			t.Fatal(op, err)
		}
	}
	read = strings.Replace(sub, "active", "canceled", 1)
	if _, err := s.Inspect(ctx, "stripe.subscription.cancel_now", p); err == nil {
		t.Fatal("accepted an ended subscription")
	}

	read, answer = `{"id":"cus_12345678","name":"Asha","email":"a@example.test"}`, `{"deleted":true}`
	p = map[string]string{"customer": "cus_12345678"}
	if f, err = s.Inspect(ctx, "stripe.customer.delete", p); err != nil || f["Subscriptions that end"] != "2" || f["Email"] != "a@example.test" {
		t.Fatal(f, err)
	}
	if _, err := s.Execute(ctx, "stripe.customer.delete", p); err != nil || last != "DELETE /v1/customers/cus_12345678" {
		t.Fatal(last, err)
	}
	for code, unknown := range map[int]bool{402: false, 403: false, 500: true} {
		status = code
		if _, err := s.Execute(ctx, "stripe.customer.delete", p); err == nil || errors.Is(err, errUnknown) != unknown {
			t.Fatal(code, err)
		}
	}
}

func TestDatabaseAddresses(t *testing.T) {
	for a, ok := range map[string]bool{
		"postgres://u:p@db.example.com/app?sslmode=verify-full": true, "postgres://u:p@db.example.com/app?sslmode=require": true, "postgres://u:p@10.0.0.4/app?sslmode=disable": true,
		"postgres://u:p@db.example.com/app": false, "postgres://u:p@db.example.com/app?sslmode=disable": false, "postgres://u:p@8.8.8.8/app?sslmode=prefer": false,
		"postgres://u:p@db.example.com/?sslmode=require": false, "host=db.example.com sslmode=require dbname=app": false, "postgres://u:sec ret@x:y/app": false,
		"postgres://u:p@localhost,db.example.com/app?sslmode=disable": false} {
		if _, err := postgresConfig(a); (err == nil) != ok || err != nil && strings.Contains(err.Error(), "sec") {
			t.Error(a, err)
		}
	}
	for a, ok := range map[string]bool{"mysql://u:p%40@db.example.com/app": true, "mysql://u:p@db.example.com:3307/app?tls=skip-verify": true, "mysql://u:p@127.0.0.1/app?tls=false": true,
		"mysql://u:p@db.example.com/app?tls=false": false, "mysql://u:p@db.example.com/app?tls=preferred": false, "mysql://db.example.com/app": false, "mysql://u:p@db.example.com": false, "postgres://u:p@h/app": false} {
		c, err := mysqlConfig(a)
		if (err == nil) != ok || strings.Contains(a, "%40") && c.Passwd != "p@" {
			t.Error(a, err)
		}
	}
}

// Runs against a throwaway PostgreSQL database when TEST_PG_URL names one.
func TestPostgres(t *testing.T) {
	a := os.Getenv("TEST_PG_URL")
	if a == "" {
		t.Skip("TEST_PG_URL is not set")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, `create table orders(id int primary key); insert into orders values (1),(2);
		create table lines(id int references orders); create view recent as select * from orders; create table "Odd$Name"(id int);
		create table parts(id int) partition by range (id); create table parts1 partition of parts for values from (1) to (10);
		create role cs_reader login; grant select on orders to cs_reader`); err != nil {
		t.Fatal(err)
	}
	defer c.Exec(ctx, "drop owned by cs_reader; drop role cs_reader")
	count := func(q string) (n int) {
		if err := c.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	d := &Database{"postgres", saved(t, a)}
	if err := d.Check(ctx); err != nil {
		t.Fatal(err)
	}
	p := map[string]string{"schema": "public", "table": "orders"}
	f, err := d.Inspect(ctx, "postgres.table.drop", p)
	if err != nil || f["Tables that point to it"] != "lines" || f["Views that use it"] != "recent" || f["Size"] != "under 1 MB" {
		t.Fatal(f, err)
	}
	for _, op := range []string{"postgres.table.drop", "postgres.table.truncate"} {
		if _, err := d.Execute(ctx, op, p); err == nil || errors.Is(err, errUnknown) || count("select count(*) from orders") != 2 {
			t.Fatal(op, "with dependants:", err)
		}
	}
	reader := &Database{"postgres", saved(t, strings.Replace(a, "postgres://"+strings.Split(strings.TrimPrefix(a, "postgres://"), "@")[0], "postgres://cs_reader", 1))}
	if _, err := reader.Inspect(ctx, "postgres.table.drop", p); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatal(err)
	}
	if _, err := reader.Execute(ctx, "postgres.table.truncate", p); err == nil || errors.Is(err, errUnknown) {
		t.Fatal(err)
	}
	c.Exec(ctx, "drop view recent; drop table lines")
	// Someone else is using the table: give up, and change nothing.
	other, _ := pgx.Connect(ctx, a)
	defer other.Close(ctx)
	other.Exec(ctx, "begin; select * from orders")
	start := time.Now()
	if _, err := d.Execute(ctx, "postgres.table.truncate", p); err == nil || errors.Is(err, errUnknown) || time.Since(start) > 15*time.Second {
		t.Fatal("busy table:", err, time.Since(start))
	}
	other.Exec(ctx, "rollback")
	if _, err := d.Execute(ctx, "postgres.table.truncate", p); err != nil || count("select count(*) from orders") != 0 {
		t.Fatal(err)
	}
	for _, name := range []string{"orders", "Odd$Name"} {
		p["table"] = name
		if _, err := d.Execute(ctx, "postgres.table.drop", p); err != nil {
			t.Fatal(name, err)
		}
		if _, err := d.Inspect(ctx, "postgres.table.drop", p); err == nil {
			t.Fatal(name, "is still there")
		}
	}
	p["table"] = "parts"
	if f, err := d.Inspect(ctx, "postgres.table.drop", p); err != nil || f["Partitions that go with it"] != "1" {
		t.Fatal(f, err)
	}
}

// Runs against a throwaway MySQL database when TEST_MYSQL_URL names one.
func TestMySQL(t *testing.T) {
	a := os.Getenv("TEST_MYSQL_URL")
	if a == "" {
		t.Skip("TEST_MYSQL_URL is not set")
	}
	ctx := context.Background()
	d := &Database{"mysql", saved(t, a)}
	if err := d.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.mysql(ctx, func(c *sql.Conn) error {
		for _, q := range []string{"create table orders(id int primary key)", "insert into orders values (1),(2)", "create table order_lines(id int, foreign key (id) references orders(id))"} {
			if _, err := c.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := map[string]string{"table": "orders"}
	f, err := d.Inspect(ctx, "mysql.table.drop", p)
	if err != nil || f["Tables that point to it"] != "order_lines" || f["Engine"] != "InnoDB" {
		t.Fatal(f, err)
	}
	for _, op := range []string{"mysql.table.drop", "mysql.table.truncate"} {
		if _, err := d.Execute(ctx, op, p); err == nil || errors.Is(err, errUnknown) || !strings.Contains(err.Error(), "MySQL refused") {
			t.Fatal(op, err)
		}
	}
	for _, x := range [][2]string{{"mysql.table.truncate", "order_lines"}, {"mysql.table.drop", "order_lines"}, {"mysql.table.drop", "orders"}} {
		if _, err := d.Execute(ctx, x[0], map[string]string{"table": x[1]}); err != nil {
			t.Fatal(x, err)
		}
	}
	if _, err := d.Inspect(ctx, "mysql.table.drop", p); err == nil {
		t.Fatal("the table is still there")
	}
}
