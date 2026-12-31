// Package tests runs the real binaries against a real PostgreSQL database.
// Set TEST_DATABASE_URL to an empty, throwaway database.
package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"countersign/packages/core"
	"countersign/packages/softkey"
)

const control, approve = "http://localhost:18080", "http://localhost:18081"

var dash = core.Site{Origin: control, RPID: "localhost"}
var appr = core.Site{Origin: approve, RPID: "localhost"}

type client struct {
	t      *testing.T
	origin string
	token  string
	cookie string
}

func (c *client) do(method, path string, in any) (int, map[string]any) {
	c.t.Helper()
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, control+path, bytes.NewReader(b))
	req.Header.Set("Origin", c.origin)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	for _, k := range res.Cookies() {
		c.cookie = k.Name + "=" + k.Value
	}
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func (c *client) ok(method, path string, in any) map[string]any {
	c.t.Helper()
	s, out := c.do(method, path, in)
	if s >= 300 {
		c.t.Fatalf("%s %s: %d %v", method, path, s, out)
	}
	return out
}

func (c *client) enrol(link string, site core.Site) (*softkey.Key, string) {
	c.t.Helper()
	inv := link[strings.Index(link, "inv_"):]
	k := softkey.New(site)
	o := c.ok("POST", "/v1/auth/options", map[string]string{"Purpose": "enrol", "Invite": inv})
	out := c.ok("POST", "/v1/auth/enrol", map[string]any{"nonce": o["nonce"], "invite": inv, "public_key": k.PublicKey, "assertion": k.Enrol(o["nonce"].(string))})
	c.token, _ = out["token"].(string)
	return k, out["person"].(string)
}

func bin(name string) string { p, _ := filepath.Abs("../bin/" + name); return p }

func runBin(t *testing.T, env []string, name string, args ...string) string {
	t.Helper()
	c := exec.Command(bin(name), args...)
	c.Env = append(os.Environ(), env...)
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, b)
	}
	return string(b)
}

func start(t *testing.T, env []string, name string, args ...string) *exec.Cmd {
	c := exec.Command(bin(name), args...)
	c.Env = append(os.Environ(), env...)
	var log bytes.Buffer
	c.Stdout, c.Stderr = &log, &log
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Process.Signal(os.Interrupt)
		c.Wait()
		if t.Failed() {
			t.Logf("%s:\n%s", name, log.String())
		}
	})
	return c
}

func find(t *testing.T, s, re string) string {
	t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("%s not found in %s", re, s)
	}
	return m[1]
}

func TestWholeFlow(t *testing.T) {
	db := os.Getenv("TEST_DATABASE_URL")
	if db == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	dir := t.TempDir()
	policy, _ := filepath.Abs("../policies/default.cedar")
	cenv := []string{"DATABASE_URL=" + db, "LISTEN=:18080", "DASHBOARD_ORIGIN=" + control, "APPROVER_ORIGIN=" + approve, "DECISION_WINDOW=10s", "EXECUTION_WINDOW=20s", "POLICY_FILE=" + policy}
	xenv := []string{"DATA_DIR=" + dir, "CONFIG_FILE=" + dir + "/config.json"}
	pub := strings.TrimSpace(runBin(t, xenv, "executor", "identity"))
	reg := runBin(t, cenv, "control", "executor-add", "--name", "test", "--public-key", pub)
	cfg := fmt.Sprintf(`{"control_url":%q,"org":%q,"approver":{"origin":%q,"rp_id":"localhost"},"rules":{"demo.database.delete":{"min_approvals":1,"groups":["approvers"]},"demo.service.deploy":{"min_approvals":1,"groups":["approvers"]}},"accounts":{"sandbox:demo":{"provider":"sandbox"}}}`,
		control, find(t, reg, `org: (\S+)`), approve)
	os.WriteFile(dir+"/config.json", []byte(cfg), 0o600)
	start(t, cenv, "control", "serve")
	for i := 0; ; i++ {
		if r, err := http.Get(control + "/healthz"); err == nil && r.StatusCode == 200 {
			break
		} else if i > 50 {
			t.Fatal("control server did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	start(t, xenv, "executor", "run")

	// Alice is an administrator. She adds Bob, and an agent that she owns.
	alice := &client{t: t, origin: control}
	aliceDash, aliceID := alice.enrol(find(t, runBin(t, cenv, "control", "person-add", "--name", "Alice", "--email", "a@example.com", "--admin", "--groups", "approvers"), `: (http\S+)`), dash)
	bobLink := alice.ok("POST", "/v1/people", map[string]any{"name": "Bob", "email": "b@example.com", "groups": []string{"approvers"}, "is_admin": true})["link"].(string)
	bob := &client{t: t, origin: control}
	bob.enrol(bobLink, dash)
	again := &client{t: t, origin: control}
	if s, _ := again.do("POST", "/v1/auth/options", map[string]string{"Purpose": "enrol", "Invite": bobLink[strings.Index(bobLink, "inv_"):]}); s != 400 {
		t.Fatal("an invitation worked twice")
	}
	bobPhone := &client{t: t, origin: approve}
	bobKey, bobID := bobPhone.enrol(bob.ok("POST", "/v1/me/approval-link", nil)["link"].(string), appr)
	alicePhone := &client{t: t, origin: approve}
	aliceKey, _ := alicePhone.enrol(alice.ok("POST", "/v1/me/approval-link", nil)["link"].(string), appr)
	agent := &client{t: t, token: alice.ok("POST", "/v1/agents", map[string]any{"name": "claude", "owner": aliceID})["token"].(string)}

	ask := func(c *client, db string) string {
		t.Helper()
		var s int
		var out map[string]any
		for i := 0; i < 50; i++ { // the executor may still be connecting
			if s, out = c.do("POST", "/v1/intents", map[string]any{"type": "demo.database.delete", "account": "sandbox:demo", "parameters": map[string]string{"database": db}, "justification": "test"}); s != 409 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if s != 202 {
			t.Fatal(s, out)
		}
		return out["request_id"].(string)
	}
	until := func(id, from string) map[string]any {
		t.Helper()
		return alice.ok("GET", "/v1/requests/"+id+"?wait=20&state="+from, nil)
	}
	decide := func(c *client, k *softkey.Key, verdict string, r map[string]any) (int, map[string]any) {
		return c.do("POST", "/v1/requests/"+r["id"].(string)+"/decisions", map[string]any{"verdict": verdict, "assertion": k.Sign(verdict, r["digest"].(string))})
	}
	want := func(r map[string]any, state, detail string) {
		t.Helper()
		if r["state"] != state || !strings.Contains(fmt.Sprint(r["detail"]), detail) {
			t.Fatalf("got %v (%v), want %s (%s)", r["state"], r["detail"], state, detail)
		}
	}

	// 1. Approved by the control server, but Bob's key is not trusted by the executor yet.
	r := until(ask(agent, "orders-test"), "preparing")
	want(r, "pending", "")
	if s, out := decide(alicePhone, aliceKey, "approve", r); s != 403 || !strings.Contains(fmt.Sprint(out["error"]), "own") {
		t.Fatal("an owner approved their own agent", s, out)
	}
	if s, _ := decide(bobPhone, bobKey, "approve", r); s != 200 {
		t.Fatal("approval refused", s)
	}
	want(until(r["id"].(string), "approved"), "failed", "does not trust")

	// 2. After the executor's operator accepts the key, the exact operation runs.
	fp := core.KeyFingerprint(bobID, bobKey.ID(), bobKey.PublicKey)
	runBin(t, xenv, "executor", "trust", "add", "--fingerprint", fp, "--name", "Bob", "--groups", "approvers")
	r = until(ask(agent, "orders-test"), "preparing")
	if s, _ := decide(bob, bobKey, "approve", r); s != 403 {
		t.Fatal("a decision was accepted from the dashboard", s)
	}
	if s, _ := bobPhone.do("POST", "/v1/requests/"+r["id"].(string)+"/decisions", map[string]any{"verdict": "approve", "assertion": bobKey.Sign("deny", r["digest"].(string))}); s != 403 {
		t.Fatal("a denial signature approved a request", s)
	}
	decide(bobPhone, bobKey, "approve", r)
	for r["state"] == "pending" || r["state"] == "approved" || r["state"] == "executing" {
		r = until(r["id"].(string), r["state"].(string))
	}
	want(r, "succeeded", "Deleted sandbox database orders-test")
	if s, _ := decide(bobPhone, bobKey, "approve", r); s != 409 {
		t.Fatal("a finished request accepted a decision", s)
	}
	want(until(ask(agent, "orders-test"), "preparing"), "failed", "no sandbox database")

	// 3. Policy, validation and access control.
	if s, _ := agent.do("POST", "/v1/intents", map[string]any{"type": "aws.iam.attach_role_policy", "account": "aws:x", "justification": "x", "parameters": map[string]string{"role_name": "r", "policy_arn": "arn:aws:iam::aws:policy/AdministratorAccess"}}); s != 403 {
		t.Fatal("policy did not block", s)
	}
	if s, _ := agent.do("GET", "/v1/evidence", nil); s != 403 {
		t.Fatal("an agent read the evidence", s)
	}
	evil := &client{t: t, origin: "https://evil.example", cookie: alice.cookie}
	if s, _ := evil.do("POST", "/v1/people", map[string]any{"name": "x", "email": "x@x", "is_admin": true}); s != 403 {
		t.Fatal("cross-site request accepted", s)
	}
	if s, _ := (&client{t: t}).do("GET", "/v1/requests", nil); s != 401 {
		t.Fatal("anonymous read accepted", s)
	}

	// 4. Nobody answers: the request expires, and nobody is locked out.
	r = until(ask(agent, "reports-old"), "preparing")
	want(until(r["id"].(string), "pending"), "expired", "Nobody decided")
	if n := len(alice.ok("GET", "/v1/lockdowns", nil)["lockdowns"].([]any)); n != 0 {
		t.Fatal("a timeout locked an account")
	}

	// 5. "Deny and report" locks the agent. Its owner cannot unlock it.
	r = until(ask(agent, "reports-old"), "preparing")
	decide(bobPhone, bobKey, "report", r)
	want(until(r["id"].(string), "pending"), "denied", "Bob")
	if s, _ := agent.do("POST", "/v1/intents", map[string]any{"type": "demo.database.delete", "account": "sandbox:demo", "parameters": map[string]string{"database": "reports-old"}, "justification": "x"}); s != 423 {
		t.Fatal("a locked agent made a request", s)
	}
	lock := alice.ok("GET", "/v1/lockdowns", nil)["lockdowns"].([]any)[0].(map[string]any)["id"].(string)
	if s, _ := alice.do("POST", "/v1/lockdowns/"+lock+"/lift", nil); s != 403 {
		t.Fatal("the owner unlocked their own agent", s)
	}
	if o := bob.ok("POST", "/v1/lockdowns/"+lock+"/lift", nil); o["lifted"] != false {
		t.Fatal("one signature lifted a lockdown")
	}
	if o := bob.ok("POST", "/v1/lockdowns/"+lock+"/lift", nil); o["lifted"] != false {
		t.Fatal("the same person counted twice")
	}

	// 6. The evidence chain is intact and cannot be edited.
	if o := alice.ok("GET", "/v1/evidence/verify", nil); o["ok"] != true || o["entries"].(float64) < 15 {
		t.Fatal(o)
	}
	if out, err := exec.Command("psql", db, "-c", "UPDATE evidence_log SET payload='x' WHERE seq=3").CombinedOutput(); err == nil || !strings.Contains(string(out), "insert only") {
		t.Fatal("evidence was edited", string(out))
	}

	// 7. Search, paging, the timeline and the overview.
	page := alice.ok("GET", "/v1/requests?limit=2", nil)
	list := page["requests"].([]any)
	if len(list) != 2 || page["more"] != true {
		t.Fatal(page)
	}
	next := alice.ok("GET", "/v1/requests?limit=2&before="+list[1].(map[string]any)["id"].(string), nil)["requests"].([]any)
	if len(next) != 2 || next[0].(map[string]any)["id"] == list[1].(map[string]any)["id"] {
		t.Fatal("paging repeated a request")
	}
	count := func(q string) int {
		t.Helper()
		return len(alice.ok("GET", "/v1/requests?"+q, nil)["requests"].([]any))
	}
	if a, b, c := count("q=reports-old"), count("q=%25"), count("state=succeeded"); a != 2 || b != 0 || c != 1 {
		t.Fatal("search or filter is wrong", a, b, c)
	}
	if s, _ := alice.do("GET", "/v1/requests?state=nonsense", nil); s != 400 {
		t.Fatal("an unknown status was accepted", s)
	}
	done := alice.ok("GET", "/v1/requests?state=succeeded", nil)["requests"].([]any)[0].(map[string]any)["id"].(string)
	steps := []string{}
	for _, e := range alice.ok("GET", "/v1/requests/"+done, nil)["timeline"].([]any) {
		steps = append(steps, e.(map[string]any)["type"].(string))
	}
	if got := strings.Join(steps, " "); got != "request.created request.sealed request.decision permit.redeemed execution.receipt" {
		t.Fatal("timeline", got)
	}
	if o := alice.ok("GET", "/v1/overview?offset=330", nil); o["states"].(map[string]any)["succeeded"] != 1.0 || o["median_seconds"] == nil || o["admin"] == nil {
		t.Fatal(o)
	}
	if s, _ := agent.do("GET", "/v1/overview", nil); s != 403 {
		t.Fatal("an agent read the overview", s)
	}
	if o := alice.ok("GET", "/v1/evidence?kind=signins", nil); len(o["evidence"].([]any)) != 4 || o["names"].(map[string]any)[aliceID] != "Alice" {
		t.Fatal(o)
	}

	// 8. The policy check says who could approve, and asks for nothing.
	check := func(typ string, params map[string]string) map[string]any {
		t.Helper()
		return alice.ok("POST", "/v1/policy/check", map[string]any{"type": typ, "account": "x", "parameters": params})
	}
	if o := check("demo.database.delete", map[string]string{"database": "orders-test"}); o["allowed"] != true || o["able"] != 1.0 {
		t.Fatal(o)
	}
	if o := check("aws.iam.attach_role_policy", map[string]string{"role_name": "r", "policy_arn": "arn:aws:iam::aws:policy/AdministratorAccess"}); o["allowed"] != false {
		t.Fatal(o)
	}

	// 8b. A person's own computer joins with a one-use code and keeps its keys.
	home := t.TempDir()
	henv := []string{"WORLO_KEYS_HOME=" + home}
	code := alice.ok("POST", "/v1/executors/invites", map[string]string{"name": "Alice's Mac"})["code"].(string)
	if s, _ := agent.do("POST", "/v1/executors/invites", map[string]string{"name": "x"}); s != 403 {
		t.Fatal("an agent made a join code", s)
	}
	if s, _ := (&client{t: t}).do("POST", "/v1/executors/join", map[string]string{"code": code, "public_key": pub, "signature": "AAAA"}); s != 400 {
		t.Fatal("a computer joined without its private key", s)
	}
	worlo := func(input string, args ...string) (string, error) {
		c := exec.Command(bin("executor"), args...)
		c.Env, c.Stdin = append(os.Environ(), henv...), strings.NewReader(input)
		b, err := c.CombinedOutput()
		return string(b), err
	}
	join := func(code string) (string, error) {
		return worlo("", "join", "--url", control, "--code", code, "--with-agents", "--no-service")
	}
	if out, err := join(code); err != nil {
		t.Fatal(out)
	}
	if out, err := join(code); err == nil || !strings.Contains(out, "works once") {
		t.Fatal("a join code worked twice", out)
	}
	start(t, henv, "executor", "run")
	if out, err := worlo("not-an-address\n", "connect", "postgres", "books"); err == nil || !strings.Contains(out, "Nothing was changed") {
		t.Fatal(out)
	}
	if out, err := worlo(db+"\n", "connect", "postgres", "books"); err != nil || !strings.Contains(out, "The dashboard shows the change") {
		t.Fatal(err, out)
	}
	sql := func(q string) string {
		t.Helper()
		out, err := exec.Command("psql", db, "-qAtc", q).CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
		return strings.TrimSpace(string(out))
	}
	sql("CREATE TABLE old_orders(n int)")
	table := map[string]any{"type": "postgres.table.drop", "account": "postgres:books", "parameters": map[string]string{"schema": "public", "table": "old_orders"}, "justification": "test"}
	mine := alice.ok("POST", "/v1/intents", table)["request_id"].(string)
	want(until(mine, "preparing"), "pending", "")
	if n := sql("SELECT count(*) FROM executors WHERE own AND accounts ? 'postgres:books'"); n != "1" {
		t.Fatal("the wrong computer has the account", n)
	}
	// The key is on the computer, and nowhere on the server.
	secret := strings.SplitN(strings.TrimPrefix(db, "postgres://"), "/", 2)[0]
	for _, q := range []string{"executors", "executor_invites", "evidence_log", "requests"} {
		if n := sql("SELECT count(*) FROM " + q + " x WHERE x::text LIKE '%" + secret + "%' OR x::text LIKE '%" + code + "%'"); n != "0" {
			t.Fatal("a secret reached the server, in", q)
		}
	}
	// A computer says nothing about its protection until its user allows it, and a change opens an incident.
	health := func() map[string]any {
		t.Helper()
		h, _ := alice.ok("GET", "/v1/watch", nil)["computers"].([]any)[0].(map[string]any)["health"].(map[string]any)
		return h
	}
	if h := health(); h != nil {
		t.Fatal("a computer reported without being asked", h)
	}
	if out, err := worlo("", "health", "on"); err != nil {
		t.Fatal(out)
	}
	h := health()
	if h == nil || h["disk"] == nil || len(h) != 5 {
		t.Fatal(h)
	}
	wentOff := false
	for k, v := range h {
		if v == "off" && !wentOff {
			wentOff = true
			sql("UPDATE executors SET health=jsonb_set(health,'{" + k + "}','\"on\"') WHERE own")
		}
	}
	if out, err := worlo(db+"\n", "connect", "postgres", "spare"); err != nil {
		t.Fatal(out)
	}
	if n := sql("SELECT count(*) FROM incidents WHERE kind='health'"); wentOff && n != "1" {
		t.Fatal("a protection went off unnoticed", n)
	}
	if out, err := worlo("", "health", "off"); err != nil || health() != nil {
		t.Fatal("it still reports", out)
	}
	var own string
	for _, e := range alice.ok("GET", "/v1/catalog", nil)["executors"].([]any) {
		if m := e.(map[string]any); m["own"] == true {
			own = m["id"].(string)
		} else if s, _ := alice.do("POST", "/v1/executors/"+m["id"].(string)+"/remove", nil); s != 404 {
			t.Fatal("the server's own executor was removed", s)
		}
	}
	alice.ok("POST", "/v1/executors/"+own+"/remove", nil)
	if s, _ := alice.do("POST", "/v1/intents", table); s != 409 {
		t.Fatal("a removed computer still gets requests", s)
	}
	if out, err := worlo("", "trust", "add", "--fingerprint", fp, "--name", "Bob", "--groups", "approvers"); err == nil || !strings.Contains(out, "removed in the dashboard") {
		t.Fatal("a removed computer still gets answers", out)
	}

	// 9. Changing who has access needs a passkey used in the last ten minutes.
	sql("UPDATE sessions SET verified_at=now()-interval '11 minutes'")
	carol := map[string]any{"name": "Carol", "email": "c@example.com", "groups": []string{}}
	if s, _ := alice.do("POST", "/v1/people", carol); s != 428 {
		t.Fatal("a stale session added a person", s)
	}
	if s, _ := alice.do("POST", "/v1/me/approval-link", nil); s != 428 {
		t.Fatal("a stale session made an approval link", s)
	}
	confirm := func(c *client, k *softkey.Key) int {
		n := c.ok("POST", "/v1/auth/options", map[string]string{"Purpose": "signin"})["nonce"].(string)
		s, _ := c.do("POST", "/v1/auth/confirm", map[string]any{"nonce": n, "assertion": k.Sign("signin", n)})
		return s
	}
	if s := confirm(bob, aliceDash); s != 403 {
		t.Fatal("someone else's passkey confirmed a session", s)
	}
	if s := confirm(alice, aliceDash); s != 200 {
		t.Fatal("confirming failed", s)
	}
	carolDash := &client{t: t, origin: control}
	carolDash.enrol(alice.ok("POST", "/v1/people", carol)["link"].(string), dash)

	// 9b. The emergency stop cancels what waits, refuses what is new, and needs both administrators to end.
	refused := func(c *client, method, path string, in any, code int) {
		t.Helper()
		if s, o := c.do(method, path, in); s != code {
			t.Fatal(method, path, "answered", s, o)
		}
	}
	reports := map[string]any{"type": "demo.database.delete", "account": "sandbox:demo", "parameters": map[string]string{"database": "reports-old"}, "justification": "x"}
	why := map[string]string{"reason": "Drill"}
	refused(carolDash, "POST", "/v1/stop", why, 403)
	refused(agent, "POST", "/v1/stop", why, 403)
	refused(alice, "POST", "/v1/stop", map[string]string{"reason": " "}, 422)
	waiting := until(ask(alice, "reports-old"), "preparing")
	want(waiting, "pending", "")
	kinds := func(c *client) string {
		t.Helper()
		out := ""
		for _, x := range c.ok("GET", "/v1/notices", nil)["notices"].([]any) {
			out += fmt.Sprint(x.(map[string]any)["kind"], " ")
		}
		return out
	}
	if k := kinds(bob); !strings.Contains(k, "decide") || !strings.Contains(k, "incident") {
		t.Fatal("Bob's notifications", k)
	}
	if k := kinds(carolDash); strings.TrimSpace(k) != "" {
		t.Fatal("Carol was told about things that are not hers", k)
	}
	alice.ok("POST", "/v1/stop", why)
	want(alice.ok("GET", "/v1/requests/"+waiting["id"].(string), nil), "cancelled", "emergency stop")
	refused(alice, "POST", "/v1/stop", why, 409)
	refused(alice, "POST", "/v1/intents", reports, 423)
	if o := carolDash.ok("GET", "/v1/requests?state=open", nil); o["stop"] == nil {
		t.Fatal("people are not told about the stop")
	}
	refused(bob, "POST", "/v1/stop/lift", nil, 428)
	sql("UPDATE sessions SET verified_at=now()")
	refused(carolDash, "POST", "/v1/stop/lift", nil, 403)
	for range 2 {
		if o := bob.ok("POST", "/v1/stop/lift", nil); o["lifted"] != false {
			t.Fatal("one administrator ended the stop alone")
		}
	}
	refused(alice, "POST", "/v1/intents", reports, 423)
	if o := alice.ok("POST", "/v1/stop/lift", nil); o["lifted"] != true {
		t.Fatal(o)
	}

	// 9c. Incidents open on their own and keep what was done about them.
	open := map[string]string{}
	for _, x := range alice.ok("GET", "/v1/incidents", nil)["incidents"].([]any) {
		m := x.(map[string]any)
		open[m["kind"].(string)] = m["id"].(string)
	}
	delete(open, "health")
	if open["refused"] == "" || open["reported"] == "" || open["stopped"] == "" || len(open) != 3 {
		t.Fatal("incidents", open)
	}
	refused(carolDash, "GET", "/v1/incidents", nil, 403)
	refused(carolDash, "GET", "/v1/incidents/"+open["stopped"], nil, 403)
	refused(alice, "POST", "/v1/incidents/"+open["stopped"], map[string]string{"state": "resolved"}, 422)
	alice.ok("POST", "/v1/incidents/"+open["stopped"], map[string]string{"state": "resolved", "note": "It was a drill"})
	if o := alice.ok("GET", "/v1/incidents/"+open["stopped"], nil); o["state"] != "resolved" || len(o["notes"].([]any)) != 1 {
		t.Fatal(o)
	}
	refused(alice, "GET", "/v1/incidents/inc_none", nil, 404)

	// 9d. Groups change who is asked, and only an administrator changes them.
	carolID := sql("SELECT id FROM principals WHERE name='Carol'")
	refused(carolDash, "POST", "/v1/principals/"+carolID+"/groups", map[string]any{"groups": []string{"approvers"}}, 403)
	refused(alice, "POST", "/v1/principals/"+carolID+"/groups", map[string]any{"groups": []string{"Not OK"}}, 422)
	alice.ok("POST", "/v1/principals/"+carolID+"/groups", map[string]any{"groups": []string{"approvers", "approvers"}})
	if o := alice.ok("GET", "/v1/principals/"+carolID, nil); fmt.Sprint(o["groups"]) != "[approvers]" {
		t.Fatal(o)
	}
	refused(carolDash, "GET", "/v1/principals/"+aliceID, nil, 403)

	// 9e. If the company chose it, a request that runs out of time pauses whoever asked.
	refused(carolDash, "POST", "/v1/settings", map[string]any{"company": "x", "timeout_pause": 0}, 403)
	refused(alice, "POST", "/v1/settings", map[string]any{"company": "x", "timeout_pause": 7}, 422)
	alice.ok("POST", "/v1/settings", map[string]any{"company": "Test company", "timeout_pause": 15})
	if o := carolDash.ok("GET", "/v1/me", nil); o["company"] != "Test company" {
		t.Fatal(o)
	}
	late := until(ask(alice, "reports-old"), "preparing")["id"].(string)
	want(until(late, "pending"), "expired", "Nobody decided")
	refused(alice, "POST", "/v1/intents", reports, 423)
	alice.ok("GET", "/v1/me", nil) // an administrator is never signed out by this
	bob.ok("POST", "/v1/principals/"+aliceID+"/resume", nil)
	alice.ok("POST", "/v1/settings", map[string]any{"company": "", "timeout_pause": 0})
	alice.ok("POST", "/v1/requests/"+ask(alice, "reports-old")+"/cancel", nil)

	// 9f. People in the security group can look and write notes, and nothing more.
	refused(carolDash, "GET", "/v1/watch", nil, 403)
	alice.ok("POST", "/v1/principals/"+carolID+"/groups", map[string]any{"groups": []string{"security"}})
	if o := carolDash.ok("GET", "/v1/watch", nil); len(o["events"].([]any)) == 0 || len(o["incidents"].([]any)) == 0 || o["counts"].(map[string]any)["admins"] != 2.0 {
		t.Fatal(o)
	}
	carolDash.ok("POST", "/v1/incidents/"+open["reported"], map[string]string{"state": "investigating", "note": "Looking"})
	for _, p := range []string{"/v1/keys", "/v1/subscriptions", "/v1/settings", "/v1/evidence", "/v1/principals"} {
		refused(carolDash, "GET", p, nil, 403)
	}
	refused(carolDash, "POST", "/v1/stop", why, 403)
	refused(agent, "GET", "/v1/watch", nil, 403)

	// 9g. Keys are listed by name. A replaced token and a cancelled code stop at once.
	spare := alice.ok("POST", "/v1/executors/invites", map[string]string{"name": "Spare"})["code"].(string)
	keys := alice.ok("GET", "/v1/keys", nil)
	if b, _ := json.Marshal(keys); strings.Contains(string(b), spare) || strings.Contains(string(b), agent.token) || strings.Contains(string(b), secret) {
		t.Fatal("the list of keys shows a key")
	}
	for _, x := range keys["links"].([]any) {
		if m := x.(map[string]any); m["name"] == "Spare" {
			alice.ok("POST", "/v1/links/"+m["id"].(string)+"/cancel", nil)
		}
	}
	if out, err := join(spare); err == nil || !strings.Contains(out, "works once") {
		t.Fatal("a cancelled code still works", out)
	}
	token := keys["tokens"].([]any)[0].(map[string]any)
	if token["used_at"] == nil {
		t.Fatal("no last use", token)
	}
	refused(carolDash, "POST", "/v1/agents/"+token["id"].(string)+"/token", nil, 403)
	refused(alice, "POST", "/v1/agents/"+aliceID+"/token", nil, 404)
	fresh := &client{t: t, token: alice.ok("POST", "/v1/agents/"+token["id"].(string)+"/token", nil)["token"].(string)}
	refused(agent, "GET", "/v1/requests", nil, 401)
	fresh.ok("GET", "/v1/requests", nil)

	// 9h. Subscriptions count forward from an old date and warn two weeks ahead.
	pay := func(name, date string, months int) map[string]any {
		return map[string]any{"name": name, "provider": "github", "plan": "Team", "price": 12.5, "currency": "INR", "months": months, "renews_on": date, "owner": aliceID}
	}
	refused(alice, "POST", "/v1/subscriptions", pay("Bad", "31/12/2026", 1), 422)
	refused(alice, "POST", "/v1/subscriptions", pay("Bad", "2026-12-31", 5), 422)
	alice.ok("POST", "/v1/subscriptions", pay("Old", "2021-01-31", 1))
	soon := alice.ok("POST", "/v1/subscriptions", pay("Soon", time.Now().AddDate(-3, 0, 3).Format(time.DateOnly), 12))["id"].(string)
	for _, x := range alice.ok("GET", "/v1/subscriptions", nil)["subscriptions"].([]any) {
		m := x.(map[string]any)
		if d := m["days"].(float64); m["price"] != 12.5 || d < 0 || m["name"] == "Old" && d > 31 || m["name"] == "Soon" && (d < 2 || d > 4) {
			t.Fatal(m)
		}
	}
	if k := kinds(alice); !strings.Contains(k, "renewal") {
		t.Fatal("no notice before a renewal", k)
	}
	if k := kinds(carolDash); strings.Contains(k, "renewal") || !strings.Contains(k, "incident") {
		t.Fatal("Carol's notifications", k)
	}
	alice.ok("POST", "/v1/subscriptions/"+soon, pay("Soon", "2030-05-01", 12))
	alice.ok("POST", "/v1/subscriptions/"+soon+"/remove", nil)
	refused(alice, "POST", "/v1/subscriptions/"+soon+"/remove", nil, 404)

	// 10. Devices: people see and end their own; administrators see everyone's.
	sessions := func(c *client) []any { t.Helper(); return c.ok("GET", "/v1/sessions", nil)["sessions"].([]any) }
	if n := len(sessions(carolDash)); n != 1 {
		t.Fatal("a member saw other people's devices", n)
	}
	var bobSession, aliceSession string
	for _, x := range sessions(alice) {
		m := x.(map[string]any)
		if m["person"] == "Bob" && m["site"] == "dashboard" {
			bobSession = m["id"].(string)
		}
		if m["current"] == true {
			aliceSession = m["id"].(string)
		}
	}
	if s, _ := carolDash.do("POST", "/v1/sessions/"+aliceSession+"/end", nil); s != 404 {
		t.Fatal("a member ended someone else's session", s)
	}
	alice.ok("POST", "/v1/sessions/"+bobSession+"/end", nil)
	if s, _ := bob.do("GET", "/v1/me", nil); s != 401 {
		t.Fatal("an ended session still works", s)
	}

	// 11. A lost phone's key stops working at once. The only sign-in key cannot be removed.
	if s, _ := alice.do("POST", "/v1/me/keys/revoke", map[string]string{"credential_id": aliceDash.ID()}); s != 409 {
		t.Fatal("the only sign-in passkey was removed", s)
	}
	if s, _ := alice.do("POST", "/v1/me/keys/revoke", map[string]string{"credential_id": bobKey.ID()}); s != 404 {
		t.Fatal("someone else's key was removed", s)
	}
	alice.ok("POST", "/v1/me/keys/revoke", map[string]string{"credential_id": aliceKey.ID()})
	if s, _ := alicePhone.do("GET", "/v1/me", nil); s != 401 {
		t.Fatal("a removed key's session still works", s)
	}
	sql("UPDATE sessions SET last_seen_at=now()-interval '3 hours' WHERE site='dashboard'")
	if s, _ := alice.do("GET", "/v1/me", nil); s != 401 {
		t.Fatal("an unused session still works", s)
	}
	if n := strings.TrimSpace(runBin(t, cenv, "control", "evidence-verify")); !strings.Contains(n, "intact") {
		t.Fatal(n)
	}
}
