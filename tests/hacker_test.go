package tests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"countersign/packages/catalog"
	"countersign/packages/core"
	"countersign/packages/softkey"
)

// computer speaks the same signed protocol as worlo-keys, and counts what it would have run.
type computer struct {
	t   *testing.T
	key ed25519.PrivateKey
	id  string
	ran map[string]int
}

func (c *computer) raw(method, path string, in any, ts, nonce string) (int, map[string]any) {
	body := []byte{}
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req, _ := http.NewRequest(method, control+path, bytes.NewReader(body))
	req.Header.Set("X-Executor", c.id)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(c.key, core.ExecutorMessage(method, path, ts, nonce, body))))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(res.Body)
	json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func (c *computer) say(method, path string, in any) (int, map[string]any) {
	return c.raw(method, path, in, fmt.Sprint(time.Now().Unix()), rand.Text())
}

func (c *computer) ok(method, path string, in any) map[string]any {
	c.t.Helper()
	s, out := c.say(method, path, in)
	if s != 200 {
		c.t.Fatal(method, path, s, out)
	}
	return out
}

// One real owner, two colleagues who approve, and one hacker with an ordinary
// account and an agent. Every operation is asked for, attacked, approved and run.
func TestHackerAgainstOwner(t *testing.T) {
	db := os.Getenv("TEST_DATABASE_URL")
	if db == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	policy, _ := filepath.Abs("../policies/default.cedar")
	env := []string{"DATABASE_URL=" + db, "LISTEN=:18080", "DASHBOARD_ORIGIN=" + control, "APPROVER_ORIGIN=" + approve, "POLICY_FILE=" + policy}
	ownerLink := find(t, runBin(t, env, "control", "person-add", "--name", "Owner", "--email", "owner@example.com", "--admin"), `: (http\S+)`)
	start(t, env, "control", "serve")
	for i := 0; ; i++ {
		if r, err := http.Get(control + "/healthz"); err == nil && r.StatusCode == 200 {
			break
		} else if i > 50 {
			t.Fatal("control server did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	owner := &client{t: t, origin: control}
	_, ownerID := owner.enrol(ownerLink, dash)
	type account struct {
		web, phone *client
		key        *softkey.Key
		dashKey    *softkey.Key
		id         string
	}
	add := func(name string, groups ...string) account {
		if groups == nil {
			groups = []string{}
		}
		a := account{web: &client{t: t, origin: control}, phone: &client{t: t, origin: approve}}
		a.dashKey, a.id = a.web.enrol(owner.ok("POST", "/v1/people", map[string]any{"name": name, "email": strings.ToLower(name) + "@example.com", "groups": groups})["link"].(string), dash)
		a.key, _ = a.phone.enrol(a.web.ok("POST", "/v1/me/approval-link", nil)["link"].(string), appr)
		return a
	}
	priya, sam, hacker := add("Priya", "approvers"), add("Sam", "approvers"), add("Hacker")
	token := func(name, of string) *client {
		return &client{t: t, token: owner.ok("POST", "/v1/agents", map[string]any{"name": name, "owner": of})["token"].(string)}
	}
	agent, hackerAgent := token("Owner agent", ownerID), token("Hacker agent", hacker.id)

	// The owner's computer joins and offers all operations.
	pub, key, _ := ed25519.GenerateKey(nil)
	pc := &computer{t: t, key: key, ran: map[string]int{}}
	code := owner.ok("POST", "/v1/executors/invites", map[string]string{"name": "Owner Mac"})["code"].(string)
	p64 := base64.StdEncoding.EncodeToString(pub)
	pc.id = owner.ok("POST", "/v1/executors/join", map[string]string{"code": code, "public_key": p64, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, core.JoinMessage(code, p64)))})["executor"].(string)
	accounts := map[string][]string{}
	for typ, op := range catalog.All {
		accounts[op.Provider+":test"] = append(accounts[op.Provider+":test"], typ)
	}
	hello := map[string]any{"accounts": accounts, "trust_hash": "x", "trusted_keys": 2, "version": core.KeysVersion, "slack": false}
	pc.ok("POST", "/v1/executor/hello", hello)
	trust := []core.TrustedKey{}
	for _, a := range []account{priya, sam} {
		trust = append(trust, core.TrustedKey{Person: a.id, Name: "x", CredentialID: a.key.ID(), PublicKey: a.key.PublicKey, Groups: []string{"approvers"}})
	}

	// The hacker's computer has a good key of its own, which nobody accepted.
	_, bad, _ := ed25519.GenerateKey(nil)
	liar := &computer{t: t, key: bad, id: pc.id}

	refused := func(what string, s int, out map[string]any) {
		t.Helper()
		if s < 400 || s >= 500 || s == 429 {
			t.Errorf("%s: %d %v", what, s, out)
		}
	}
	decide := func(c *client, k *softkey.Key, verdict string, r map[string]any) (int, map[string]any) {
		return c.do("POST", "/v1/requests/"+r["id"].(string)+"/decisions", map[string]any{"verdict": verdict, "assertion": k.Sign(verdict, r["digest"].(string))})
	}
	ask := func(c *client, typ string) (int, map[string]any) {
		op, p := catalog.All[typ], map[string]string{}
		for _, x := range op.Parameters {
			p[x.Name] = x.Example
		}
		return c.do("POST", "/v1/intents", map[string]any{"type": typ, "account": op.Provider + ":test", "parameters": p, "justification": "Test"})
	}
	// The computer reads the target, so the request can be decided.
	inspect := func(c *client, id string) map[string]any {
		t.Helper()
		if w := pc.ok("GET", "/v1/executor/work?wait=5", nil); w["kind"] != "inspect" || w["request_id"] != id {
			t.Fatal(w)
		}
		pc.ok("POST", "/v1/executor/inspections", map[string]any{"request_id": id, "facts": map[string]string{"Seen": "test"}, "error": ""})
		return c.ok("GET", "/v1/requests/"+id, nil)
	}

	var spare core.Assertion // a real approval by Priya, for something else
	last := ""
	for _, typ := range slices.Sorted(maps.Keys(catalog.All)) {
		op := catalog.All[typ]
		s, out := ask(agent, typ)
		if s != 202 {
			t.Fatal(typ, s, out)
		}
		id := out["request_id"].(string)
		r := inspect(owner, id)
		need := 2
		if op.Reversible || op.Provider == "sandbox" {
			need = 1
		}
		if r["state"] != "pending" || int(out["approvals_required"].(float64)) != need {
			t.Fatal(typ, r["state"], out)
		}

		// The hacker tries everything on it.
		for name, c := range map[string]*client{"web": hacker.web, "phone": hacker.phone, "agent": hackerAgent, "nobody": {t: t}} {
			s, out = c.do("GET", "/v1/requests/"+id, nil)
			refused(typ+" read by "+name, s, out)
			s, out = c.do("POST", "/v1/requests/"+id+"/cancel", nil)
			refused(typ+" cancelled by "+name, s, out)
			s, out = decide(c, hacker.key, "approve", r)
			refused(typ+" approved by "+name, s, out)
		}
		s, out = decide(priya.phone, hacker.key, "approve", r)
		refused(typ+" approved with the hacker's passkey in Priya's session", s, out)
		s, out = decide(hacker.phone, priya.key, "approve", r)
		refused(typ+" approved with Priya's passkey in the hacker's session", s, out)
		s, out = decide(priya.phone, priya.dashKey, "approve", r)
		refused(typ+" approved with a sign-in passkey", s, out)
		if spare.CredentialID != "" {
			s, out = priya.phone.do("POST", "/v1/requests/"+id+"/decisions", map[string]any{"verdict": "approve", "assertion": spare})
			refused(typ+" approved with an approval of another request", s, out)
		}
		s, out = liar.say("GET", "/v1/executor/work", nil)
		refused(typ+" work read by a false computer", s, out)

		// The real people approve it.
		if s, out = decide(priya.phone, priya.key, "approve", r); s != 200 {
			t.Fatal(typ, s, out)
		}
		spare = priya.key.Sign("approve", r["digest"].(string))
		if need == 2 {
			decide(priya.phone, priya.key, "approve", r)
			if x := owner.ok("GET", "/v1/requests/"+id, nil); x["state"] != "pending" {
				t.Fatal(typ, "one person counted twice", x["state"])
			}
			decide(sam.phone, sam.key, "approve", r)
		}
		w := pc.ok("GET", "/v1/executor/work?wait=5", nil)
		if w["kind"] != "execute" || w["request_id"] != id {
			t.Fatal(typ, w)
		}
		e, digest, err := core.OpenEnvelope([]byte(w["envelope"].(string)))
		var got []core.Approval
		b, _ := json.Marshal(w["approvals"])
		json.Unmarshal(b, &got)
		if err == nil {
			err = core.Authorize(e, digest, got, trust, core.Rule{MinApprovals: int64(need), Groups: []string{"approvers"}}, appr, time.Now())
		}
		if err != nil || e.Type != typ || digest != r["digest"] {
			t.Fatal(typ, "the computer would refuse a real approval", err)
		}
		permit := "/v1/permits/" + w["permit_id"].(string) + "/redeem"
		s, out = liar.say("POST", permit, nil)
		refused(typ+" permit used by a false computer", s, out)
		pc.ok("POST", permit, nil)
		pc.ran[typ]++
		s, out = pc.say("POST", permit, nil)
		refused(typ+" permit used twice", s, out)

		receipt, _ := core.Canonical(core.Receipt{RequestID: id, Digest: digest, State: "succeeded", Detail: "done", FinishedAt: core.Stamp(time.Now())})
		body := func(k ed25519.PrivateKey) map[string]string {
			return map[string]string{"receipt": string(receipt), "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(k, append([]byte("countersign/v1/receipt\n"), receipt...)))}
		}
		s, out = pc.say("POST", "/v1/executor/receipts", body(bad))
		refused(typ+" false receipt", s, out)
		pc.ok("POST", "/v1/executor/receipts", body(key))
		if x := owner.ok("GET", "/v1/requests/"+id, nil); x["state"] != "succeeded" {
			t.Fatal(typ, x["state"])
		}
		s, out = decide(sam.phone, sam.key, "approve", r)
		refused(typ+" approved again when finished", s, out)
		last = id
	}
	if len(pc.ran) != len(catalog.All) {
		t.Fatal(len(pc.ran), "operations ran")
	}

	// What the hacker asks for themself waits for someone else, and only so many can wait.
	s, out := ask(hacker.web, "github.repository.delete")
	mine := inspect(hacker.web, out["request_id"].(string))
	for _, c := range []*client{hacker.phone, hacker.web} {
		s, out = decide(c, hacker.key, "approve", mine)
		refused("own request approved", s, out)
	}
	s, out = ask(hackerAgent, "github.repository.delete")
	r := inspect(hacker.web, out["request_id"].(string))
	s, out = decide(hacker.phone, hacker.key, "approve", r)
	refused("own agent's request approved", s, out)
	for range 12 {
		s, out = ask(hacker.web, "demo.database.delete")
	}
	if s != 429 {
		t.Fatal("requests without a limit", s)
	}
	if n := len(hacker.web.ok("GET", "/v1/requests?limit=100", nil)["requests"].([]any)); n != 10 {
		t.Fatal("the hacker sees", n, "requests")
	}
	s, out = hacker.web.do("POST", "/v1/intents", map[string]any{"type": "aws.iam.attach_role_policy", "account": "aws:test", "justification": "x", "parameters": map[string]string{"role_name": "r", "policy_arn": "arn:aws:iam::aws:policy/AdministratorAccess"}})
	refused("full AWS access", s, out)

	// The hacker's computer: false signatures, an old clock, and a message sent twice.
	now, nonce := fmt.Sprint(time.Now().Unix()), rand.Text()
	s, out = liar.say("POST", "/v1/executor/hello", hello)
	refused("false hello", s, out)
	if s, _ = pc.raw("POST", "/v1/executor/hello", hello, now, nonce); s != 200 {
		t.Fatal(s)
	}
	s, out = pc.raw("POST", "/v1/executor/hello", hello, now, nonce)
	refused("the same message twice", s, out)
	s, out = pc.raw("POST", "/v1/executor/hello", hello, fmt.Sprint(time.Now().Add(-10*time.Minute).Unix()), rand.Text())
	refused("an old message", s, out)
	s, out = (&client{t: t}).do("POST", "/v1/executors/join", map[string]string{"code": code, "public_key": p64, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, core.JoinMessage(code, p64)))})
	refused("a used join code", s, out)

	// Every address the server has, as nobody, as the hacker and as the hacker's agent.
	files, _ := filepath.Glob("../services/control/*.go")
	routes := []string{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, m := range regexp.MustCompile(`h\("((?:GET|POST) /v1/[^"]+)"`).FindAllStringSubmatch(string(b), -1) {
			routes = append(routes, m[1])
		}
	}
	slices.Sort(routes)
	if len(routes) < 60 {
		t.Fatal("only", len(routes), "addresses found")
	}
	open := map[string]string{ // what each may use; anything else must be refused
		"nobody": "GET /v1/push-key GET /v1/status",
		"agent":  "GET /v1/catalog GET /v1/me GET /v1/push-key GET /v1/requests GET /v1/requests/{id} GET /v1/status",
		"hacker": "GET /v1/catalog GET /v1/me GET /v1/push-key GET /v1/requests GET /v1/requests/{id} GET /v1/notices GET /v1/overview GET /v1/sessions GET /v1/status POST /v1/me/approval-link POST /v1/notices/seen",
		// The approval app: an approver sees requests, an administrator may also look at what is tracked.
		"approver's phone": "GET /v1/catalog GET /v1/me GET /v1/push-key GET /v1/requests GET /v1/requests/{id} GET /v1/status POST /v1/me/devices/remove",
		"admin's phone":    "GET /v1/agents GET /v1/catalog GET /v1/evidence GET /v1/incidents GET /v1/me GET /v1/push-key GET /v1/requests GET /v1/requests/{id} GET /v1/status GET /v1/watch POST /v1/me/devices/remove",
	}
	// Real things that belong to someone else, so a refusal is about who asks.
	owner.ok("POST", "/v1/incidents", map[string]string{"title": "Private", "detail": "x", "severity": "high"})
	owner.ok("POST", "/v1/executors/invites", map[string]string{"name": "Spare"})
	owner.ok("POST", "/v1/subscriptions", map[string]any{"name": "Private", "provider": "", "plan": "", "price": 1, "currency": "INR", "months": 1, "renews_on": "2030-01-01", "owner": ownerID})
	owner.ok("POST", "/v1/principals/"+sam.id+"/lockdown", map[string]string{"reason": "Test"})
	first := func(path, list string) string {
		t.Helper()
		return owner.ok("GET", path, nil)[list].([]any)[0].(map[string]any)["id"].(string)
	}
	victim := map[string]string{"executors": pc.id, "requests": last, "principals": ownerID, "agents": find(t, fmt.Sprint(owner.ok("GET", "/v1/keys", nil)["tokens"]), `id:(\S+?)[ \]]`),
		"incidents": first("/v1/incidents", "incidents"), "links": first("/v1/keys", "links"), "subscriptions": first("/v1/subscriptions", "subscriptions"),
		"lockdowns": first("/v1/lockdowns", "lockdowns"), "sessions": first("/v1/sessions", "sessions"), "permits": "prm_x"}
	evidence := func() float64 { return owner.ok("GET", "/v1/evidence/verify", nil)["entries"].(float64) }
	ownerPhone := &client{t: t, origin: approve}
	ownerPhone.enrol(owner.ok("POST", "/v1/me/approval-link", nil)["link"].(string), appr)
	for _, path := range []string{"/v1/watch", "/v1/incidents", "/v1/evidence", "/v1/agents"} {
		ownerPhone.ok("GET", path, nil)
	}
	s, got := ownerPhone.do("GET", "/v1/evidence?all=1", nil)
	refused("downloading the full history on a phone", s, got)
	for name, c := range map[string]*client{"nobody": {t: t, origin: control}, "agent": hackerAgent, "hacker": hacker.web, "approver's phone": priya.phone, "admin's phone": ownerPhone} {
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			if strings.HasSuffix(path, "/signout") || strings.HasSuffix(path, "/end-others") {
				continue // these only ever act on the caller
			}
			parts := strings.Split(path, "/")
			if strings.Contains(path, "{id}") && victim[parts[2]] == "" {
				t.Fatal("nothing to attack for", route)
			}
			path = strings.Replace(path, "{id}", victim[parts[2]], 1)
			s, out := c.do(method, strings.Replace(path, "{fingerprint}", "x", 1), map[string]string{})
			if s < 300 && !slices.Contains(strings.Split(strings.ReplaceAll(strings.ReplaceAll(open[name], " GET", "\nGET"), " POST", "\nPOST"), "\n"), route) {
				b, _ := json.Marshal(out)
				t.Errorf("%s may use %s: %.300s", name, route, b)
			}
			t.Log(name, route, s, out["error"])
			if s >= 500 {
				t.Errorf("%s broke %s: %d %v", name, route, s, out)
			}
		}
	}

	// Attempts to become someone else.
	before := evidence()
	for what, f := range map[string]func() (int, map[string]any){
		"administrator groups": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/principals/"+hacker.id+"/groups", map[string]any{"groups": []string{"approvers"}})
		},
		"new administrator": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/people", map[string]any{"name": "x", "email": "x@example.com", "groups": []string{}, "is_admin": true})
		},
		"agent owned by the owner": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/agents", map[string]any{"name": "x", "owner": ownerID})
		},
		"locking the owner": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/principals/"+ownerID+"/lockdown", map[string]string{"reason": "x"})
		},
		"emergency stop": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/stop", map[string]string{"reason": "x"})
		},
		"a computer": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/executors/invites", map[string]string{"name": "x"})
		},
		"removing the owner's computer": func() (int, map[string]any) { return hacker.web.do("POST", "/v1/executors/"+pc.id+"/remove", nil) },
		"revoking Priya's passkey": func() (int, map[string]any) {
			return hacker.web.do("POST", "/v1/me/keys/revoke", map[string]string{"credential_id": priya.key.ID()})
		},
		"a changed cookie": func() (int, map[string]any) {
			return (&client{t: t, origin: control, cookie: owner.cookie[:len(owner.cookie)-3] + "abc"}).do("GET", "/v1/me", nil)
		},
		"the owner's browser on a false site": func() (int, map[string]any) {
			return (&client{t: t, origin: "https://worlo.example.evil", cookie: owner.cookie}).do("POST", "/v1/stop", map[string]string{"reason": "x"})
		},
		"the approval page used as a dashboard": func() (int, map[string]any) {
			return priya.phone.do("POST", "/v1/intents", map[string]any{"type": "demo.database.delete"})
		},
		"a sign-in that claims Priya's passkey": func() (int, map[string]any) {
			c := &client{t: t, origin: control}
			o := c.ok("POST", "/v1/auth/options", map[string]string{"Purpose": "signin"})
			a := hacker.dashKey.Sign("signin", o["nonce"].(string))
			a.CredentialID = priya.dashKey.ID()
			return c.do("POST", "/v1/auth/signin", map[string]any{"nonce": o["nonce"], "assertion": a})
		},
	} {
		s, out := f()
		refused(what, s, out)
	}
	if after := evidence(); after != before {
		t.Error("a refused attempt changed something:", before, after)
	}

	// The owner locks the hacker. Everything the hacker has stops at once.
	owner.ok("POST", "/v1/principals/"+hacker.id+"/lockdown", map[string]string{"reason": "Attack"})
	for name, c := range map[string]*client{"web": hacker.web, "phone": hacker.phone} {
		if s, _ := c.do("GET", "/v1/me", nil); s != 401 {
			t.Error("a locked account is still signed in:", name, s)
		}
	}
	s, out = ask(hackerAgent, "demo.database.delete")
	refused("the locked person's agent asked", s, out)
	if s, out = ask(agent, "demo.database.delete"); s != 202 {
		t.Error("the owner was stopped too", s, out)
	}
	if o := owner.ok("GET", "/v1/evidence/verify", nil); o["ok"] != true {
		t.Fatal(o)
	}
}
