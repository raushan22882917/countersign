package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"

	"countersign/packages/catalog"
)

// Payments and identity: sign-in, facts, the exact change, and every outcome.
func TestMoneyAndPeople(t *testing.T) {
	private, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(private)
	google, _ := json.Marshal(map[string]string{"client_email": "c@p.iam", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	long := strings.Repeat("a", 24)
	basic := func(s string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(s)) }
	const (
		pay, sub  = "pay_29QQoUBi66xm2f", "sub_00000000000001"
		cap1      = "2GG279541U471931P"
		psub      = "I-BW452GLLEP1G"
		okta      = "00ub0oNGTSWTBKOLGLNR"
		role      = "fe930be7-5e62-47db-91af-98c3a49a38b1"
		rz        = "https://api.razorpay.com/v1/"
		pp        = "https://api-m.sandbox.paypal.com/"
		ok        = "https://acme.okta.com/api/v1/users/" + okta
		graph     = "https://graph.microsoft.com/v1.0/"
		directory = "https://admin.googleapis.com/admin/directory/v1/users/"
	)
	accounts := map[string]AccountCfg{
		"razorpay": {TokenFile: saved(t, "rzp_test_abc:secret1")}, "paypal": {TokenFile: saved(t, long+":"+long), Scope: "sandbox"}, "okta": {TokenFile: keyFile(t), Scope: "acme.okta.com"},
		"entra": {TokenFile: saved(t, guid+":"+guid+":se~cr.et")}, "googleworkspace": {TokenFile: saved(t, string(google)), Scope: "admin@acme.example"},
	}
	signed := map[string]string{"razorpay": basic("rzp_test_abc:secret1"), "paypal": "Bearer short-lived", "okta": "SSWS test-key", "entra": "Bearer short-lived", "googleworkspace": "Bearer short-lived"}
	reads := map[string]string{
		rz + "payments?count=1": `{}`, rz + "payments/" + pay: `{"id":"` + pay + `","status":"captured","currency":"INR","amount":50000,"amount_refunded":10000,"email":"a@b.test","method":"upi"}`,
		rz + "subscriptions/" + sub:                  `{"id":"` + sub + `","status":"active","plan_id":"plan_1","current_end":1449252889}`,
		pp + "v2/payments/captures/" + cap1:          `{"id":"` + cap1 + `","status":"COMPLETED","amount":{"currency_code":"USD","value":"100.00"}}`,
		pp + "v1/billing/subscriptions/" + psub:      `{"id":"` + psub + `","status":"ACTIVE","plan_id":"P-1","subscriber":{"email_address":"a@b.test"}}`,
		"https://acme.okta.com/api/v1/users?limit=1": `[]`, ok: `{"id":"` + okta + `","status":"ACTIVE","profile":{"login":"sam@acme.example","firstName":"Sam","lastName":"Roy"}}`,
		ok + "/roles":                     `[{"type":"USER_ADMIN","label":"User Administrator"},{"type":"APP_ADMIN"}]`,
		graph + "users?$top=1&$select=id": `{}`, graph + "users/" + guid: `{"id":"` + guid + `","displayName":"Sam","userPrincipalName":"sam@acme.example","accountEnabled":true}`,
		graph + "roleManagement/directory/roleDefinitions/" + role: `{"displayName":"Global Administrator","description":"Everything","isEnabled":true}`,
		directory + "admin@acme.example":                           `{"id":"1","primaryEmail":"admin@acme.example","isAdmin":true}`,
		directory + "sam@acme.example":                             `{"id":"42","primaryEmail":"sam@acme.example","name":{"fullName":"Sam Roy"}}`,
		directory + "alias@acme.example":                           `{"id":"42","primaryEmail":"sam@acme.example"}`,
	}
	user, mail := map[string]string{"user_id": guid}, map[string]string{"email": "sam@acme.example"}
	for _, c := range []struct {
		op                       string
		params                   map[string]string
		fact, want, change, send string
		status                   int
		answer                   string
	}{
		{"razorpay.payment.refund", map[string]string{"payment": pay, "amount": "12.5"}, "Refund", "12.50 INR", "POST " + rz + "payments/" + pay + "/refund", `{"amount":1250,"speed":"normal"}`, 200, `{"id":"rfnd_1","status":"processed"}`},
		{"razorpay.subscription.cancel", map[string]string{"subscription": sub}, "Paid until", "2015-12-04", "POST " + rz + "subscriptions/" + sub + "/cancel", `{"cancel_at_cycle_end":false}`, 200, `{"status":"cancelled"}`},
		{"paypal.payment.refund", map[string]string{"capture": cap1, "amount": "12.5"}, "Refund", "12.50 USD", "POST " + pp + "v2/payments/captures/" + cap1 + "/refund", `{"amount":{"currency_code":"USD","value":"12.50"}}`, 201, `{"id":"1JU","status":"COMPLETED"}`},
		{"paypal.subscription.cancel", map[string]string{"subscription": psub}, "Customer", "a@b.test", "POST " + pp + "v1/billing/subscriptions/" + psub + "/cancel", `{"reason":"Approved in Countersign"}`, 204, ""},
		{"okta.user.suspend", map[string]string{"user_id": okta}, "Admin roles now", "APP_ADMIN, User Administrator", "POST " + ok + "/lifecycle/suspend", "", 200, ""},
		{"okta.user.deactivate", map[string]string{"user_id": okta}, "Name", "Sam Roy", "POST " + ok + "/lifecycle/deactivate", "", 200, ""},
		{"okta.user.grant_role", map[string]string{"user_id": okta, "role": "SUPER_ADMIN"}, "Signs in as", "sam@acme.example", "POST " + ok + "/roles", `{"type":"SUPER_ADMIN"}`, 201, ""},
		{"entra.user.disable", user, "Can sign in", "yes", "PATCH " + graph + "users/" + guid, `{"accountEnabled":false}`, 204, ""},
		{"entra.user.delete", user, "Name", "Sam", "DELETE " + graph + "users/" + guid, "", 204, ""},
		{"entra.role.grant", map[string]string{"user_id": guid, "role_id": role}, "Role", "Global Administrator", "POST " + graph + "roleManagement/directory/roleAssignments", `{"principalId":"` + guid + `","roleDefinitionId":"` + role + `","directoryScopeId":"/"}`, 201, `{"id":"x"}`},
		{"googleworkspace.user.suspend", mail, "User ID", "42", "PUT " + directory + "42", `{"suspended":true}`, 200, `{"suspended":true}`},
		{"googleworkspace.user.delete", mail, "Administrator now", "no", "DELETE " + directory + "42", "", 204, ""},
		{"googleworkspace.user.make_admin", mail, "Name", "Sam Roy", "POST " + directory + "42/makeAdmin", `{"status":true}`, 204, ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			op, err := catalog.Validate(c.op, c.params)
			if err != nil {
				t.Fatal(err)
			}
			cfg := accounts[op.Provider]
			cfg.Provider = op.Provider
			p, err := openProvider(cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			status, answer, gone, signIns, last, sent := c.status, c.answer, false, 0, "", ""
			h := map[string]func() *client{}
			switch x := p.(type) {
			case *Razorpay:
				h["c"] = func() *client { return x.client }
			case *PayPal:
				h["c"] = func() *client { return x.client }
			case *Okta:
				h["c"] = func() *client { return x.client }
			case *Entra:
				h["c"] = func() *client { return x.client }
			case *Workspace:
				h["c"] = func() *client { return x.client }
			}
			h["c"]().http.Transport = fakeCloud(func(w http.ResponseWriter, q *http.Request) {
				b := []byte{}
				if q.Body != nil {
					b, _ = io.ReadAll(q.Body)
				}
				if strings.HasSuffix(q.URL.Path, "/token") {
					signIns++
					q.Body = io.NopCloser(strings.NewReader(string(b)))
					q.ParseForm()
					switch q.URL.Host {
					case "api-m.sandbox.paypal.com":
						if id, secret, _ := q.BasicAuth(); id != long || secret != long {
							t.Error("PayPal sign-in without its key")
						}
					case "login.microsoftonline.com":
						if q.PostForm.Get("scope") != "https://graph.microsoft.com/.default" {
							t.Error("wrong scope", q.PostForm)
						}
					case "oauth2.googleapis.com":
						raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(q.PostForm.Get("assertion"), ".")[1])
						var claims map[string]any
						if json.Unmarshal(raw, &claims); claims["sub"] != "admin@acme.example" || claims["scope"] != "https://www.googleapis.com/auth/admin.directory.user" {
							t.Error("wrong claims", claims)
						}
					default:
						t.Error("signed in at", q.URL.Host)
					}
					io.WriteString(w, `{"access_token":"short-lived","expires_in":3600}`)
					return
				}
				if q.Header.Get("Authorization") != signed[op.Provider] {
					t.Error("wrong key for", q.URL)
				}
				if q.Method == "GET" {
					at := q.URL.String()
					if i := strings.Index(at, "?$select=id,displayName"); i > 0 {
						at = at[:i]
					}
					if v, ok := reads[at]; ok && !gone {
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
			if m, ok := f["Mode"]; ok && m != "Test, no real money" {
				t.Fatal(m)
			}
			if done, err := p.Execute(ctx, c.op, c.params); err != nil || done == "" || last != c.change || !sameJSON(sent, c.send) {
				t.Fatal(last, sent, err)
			}
			for s, want := range map[int]string{401: "failure", 403: "failure", 422: "failure", 500: "unknown"} {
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
			if signIns > 1 {
				t.Fatal("signed in", signIns, "times")
			}
			for param, value := range map[string]string{"amount": "400.01", "role": "USER_ADMIN", "email": "alias@acme.example"} {
				if _, ok := c.params[param]; !ok || op.Provider == "paypal" {
					continue
				}
				wrong := map[string]string{}
				for k, v := range c.params {
					wrong[k] = v
				}
				wrong[param] = value // more than is left, a role they have, another address
				if _, err := p.Inspect(ctx, c.op, wrong); err == nil {
					t.Fatal("accepted", param, value)
				}
			}
			gone = true
			if _, err := p.Inspect(ctx, c.op, c.params); err == nil {
				t.Fatal("accepted a target that is not there")
			}
		})
	}
	// Countersign must not lock itself out.
	w, _ := newWorkspace(accounts["googleworkspace"])
	for _, op := range []string{"googleworkspace.user.suspend", "googleworkspace.user.delete"} {
		if _, err := w.Execute(context.Background(), op, map[string]string{"email": "admin@acme.example"}); outcome(err) != "failure" {
			t.Fatal(op, err)
		}
	}
}

func TestMoneyAndPeopleAccounts(t *testing.T) {
	f := keyFile(t)
	for _, c := range []struct {
		provider, scope string
		ok              bool
	}{{"okta", "acme.okta.com", true}, {"okta", "acme.oktapreview.com", true}, {"okta", "acme.okta.com.evil.test", false}, {"okta", "okta.com", false}, {"okta", "evil.test/.okta.com", false},
		{"paypal", "live", true}, {"paypal", "", false}, {"paypal", "evil.test", false}, {"googleworkspace", "admin@acme.example", true}, {"googleworkspace", "admin", false}} {
		if _, err := openProvider(AccountCfg{Provider: c.provider, TokenFile: f, Scope: c.scope}, ""); (err == nil) != c.ok {
			t.Error(c, err)
		}
	}
	r, _ := newRazorpay("https://api.razorpay.com", AccountCfg{TokenFile: saved(t, "rzp_live_abc:secret")})
	if m, err := r.live(); err != nil || m != "Live, real money" {
		t.Fatal(m, err)
	}
}
