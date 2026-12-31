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
	_, aliceID := alice.enrol(find(t, runBin(t, cenv, "control", "person-add", "--name", "Alice", "--email", "a@example.com", "--admin", "--groups", "approvers"), `: (http\S+)`), dash)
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
}
