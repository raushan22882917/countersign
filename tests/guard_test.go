package tests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"countersign/packages/core"
)

// Agents' own keys, limits, freezing and the key gate, with the real programs.
func TestGuard(t *testing.T) {
	db := os.Getenv("TEST_DATABASE_URL")
	if db == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	policy, _ := filepath.Abs("../policies/default.cedar")
	cenv := []string{"DATABASE_URL=" + db, "LISTEN=:18080", "DASHBOARD_ORIGIN=" + control, "APPROVER_ORIGIN=" + approve, "DECISION_WINDOW=60s", "EXECUTION_WINDOW=20s", "POLICY_FILE=" + policy}
	xdir := t.TempDir()
	xenv := []string{"DATA_DIR=" + xdir, "CONFIG_FILE=" + xdir + "/config.json"}
	reg := runBin(t, cenv, "control", "executor-add", "--name", "guard", "--public-key", strings.TrimSpace(runBin(t, xenv, "executor", "identity")))
	os.WriteFile(xdir+"/config.json", fmt.Appendf(nil, `{"control_url":%q,"org":%q,"approver":{"origin":%q,"rp_id":"localhost"},"rules":{"demo.database.delete":{"min_approvals":1,"groups":["approvers"]},"demo.service.deploy":{"min_approvals":1,"groups":["approvers"]}},"accounts":{"sandbox:demo":{"provider":"sandbox"}}}`,
		control, find(t, reg, `org: (\S+)`), approve), 0o600)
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
	sql := func(q string) string {
		t.Helper()
		b, err := exec.Command("psql", db, "-qAtc", q).CombinedOutput()
		if err != nil {
			t.Fatal(string(b))
		}
		return strings.TrimSpace(string(b))
	}
	admin := &client{t: t, origin: control}
	_, adminID := admin.enrol(find(t, runBin(t, cenv, "control", "person-add", "--name", "Gita", "--email", "guard@example.com", "--admin", "--groups", "approvers"), `: (http\S+)`), dash)

	// 1. One code sets up several agents. Each has a key of its own, made on that computer.
	home := t.TempDir()
	code := admin.ok("POST", "/v1/agent-codes", map[string]string{"name": "Office Mac", "owner": adminID})["code"].(string)
	for _, d := range []string{".cursor", ".claude"} {
		os.MkdirAll(home+"/"+d, 0o700)
	}
	cli := func(args ...string) (string, error) {
		c := exec.Command(bin("cli"), args...)
		c.Env = append(os.Environ(), "HOME="+home)
		b, err := c.CombinedOutput()
		return string(b), err
	}
	if out, err := cli("setup", "claude", "cursor", "--url", control, "--code", code, "--yes"); err != nil {
		t.Fatal(err, out)
	} else if strings.Contains(out, "agt_") {
		t.Fatal("a key was printed")
	}
	type saved struct {
		Token  string
		Tokens map[string]string
		Renew  map[string]struct{ ID, Key, Next string }
	}
	read := func() (s saved) {
		b, err := os.ReadFile(home + "/.countersign/config.json")
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(b, &s)
		return
	}
	s := read()
	if s.Tokens["claude"] == "" || s.Tokens["claude"] == s.Tokens["cursor"] || s.Renew["claude"].ID == s.Renew["cursor"].ID {
		t.Fatal("the agents share something")
	}
	if i, _ := os.Stat(home + "/.countersign/config.json"); i.Mode().Perm() != 0o600 {
		t.Fatal("others can read the keys", i.Mode())
	}
	if out, err := cli("setup", "claude", "--url", control, "--code", code, "--yes"); err == nil {
		t.Fatal("a code worked twice", out)
	}
	if now := read(); now.Tokens["claude"] != s.Tokens["claude"] {
		t.Fatal("a refused code changed the keys")
	}
	claude, cursor := s.Renew["claude"].ID, s.Renew["cursor"].ID
	as := func(tok string) *client { return &client{t: t, token: tok} }
	ask := func(c *client, name string) (int, map[string]any) {
		t.Helper()
		var st int
		var out map[string]any
		for range 50 {
			if st, out = c.do("POST", "/v1/intents", map[string]any{"type": "demo.database.delete", "account": "sandbox:demo", "parameters": map[string]string{"database": name}, "justification": "test"}); st != 409 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return st, out
	}

	// 2. One click stops every old key. A copy is dead at once; the real agents carry on by themselves.
	leaked := s.Tokens["claude"]
	if st, _ := as(leaked).do("GET", "/v1/catalog", nil); st != 200 {
		t.Fatal(st)
	}
	admin.ok("POST", "/v1/agents/renew", map[string]string{"id": ""})
	if st, _ := as(leaked).do("GET", "/v1/catalog", nil); st != 401 {
		t.Fatal("a leaked key still works", st)
	}
	var wg sync.WaitGroup
	fails := make(chan string, 16)
	for range 8 { // several windows of one agent at the same moment
		wg.Go(func() {
			if out, _ := cli("check"); strings.Contains(out, "its key:") || !strings.Contains(out, "Claude") {
				fails <- out
			}
		})
	}
	wg.Wait()
	select {
	case f := <-fails:
		t.Fatal("an agent did not renew its key", f)
	default:
	}
	if n := sql("SELECT count(*) FROM evidence_log WHERE type='agent.renewed' AND payload::jsonb->>'agent'='" + claude + "'"); n != "1" {
		t.Fatal(n, "renewals instead of one")
	}
	s2 := read()
	if s2.Tokens["claude"] == leaked || s2.Renew["claude"].Next != "" {
		t.Fatal("the key did not change")
	}
	if st, _ := as(leaked).do("GET", "/v1/catalog", nil); st != 401 {
		t.Fatal("the leaked key came back")
	}

	admin.ok("POST", "/v1/agents/renew", map[string]string{"id": cursor})

	// 3. Renewing needs the private key, a fresh time, and never works twice.
	sign := func(agent, key, token string, at int64) map[string]any {
		seed, _ := base64.StdEncoding.DecodeString(key)
		h := sha256.Sum256([]byte(token))
		th := hex.EncodeToString(h[:])
		return map[string]any{"agent": agent, "token_hash": th, "at": at, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), core.RenewMessage(agent, th, at)))}
	}
	nobody, now := &client{t: t}, func() int64 { return time.Now().UnixMilli() }
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherKey, cursorKey := base64.StdEncoding.EncodeToString(other.Seed()), s2.Renew["cursor"].Key
	changed := sign(cursor, cursorKey, "agt_new", now())
	changed["token_hash"] = sign(cursor, cursorKey, "agt_evil", now())["token_hash"]
	for what, b := range map[string]map[string]any{
		"another key":           sign(cursor, otherKey, "agt_new", now()),
		"another agent's key":   sign(cursor, s2.Renew["claude"].Key, "agt_new", now()),
		"an old signature":      sign(cursor, cursorKey, "agt_new", now()-6*60_000),
		"a future signature":    sign(cursor, cursorKey, "agt_new", now()+6*60_000),
		"a swapped token":       changed,
		"a person":              sign(adminID, cursorKey, "agt_new", now()),
		"an unknown agent":      sign("agp_x", cursorKey, "agt_new", now()),
		"no signature":          {"agent": cursor, "token_hash": changed["token_hash"], "at": now(), "signature": ""},
		"a signature of a sort": {"agent": cursor, "token_hash": "zz", "at": now(), "signature": "eA=="},
	} {
		if st, out := nobody.do("POST", "/v1/agent-key/renew", b); st != 401 {
			t.Error(what, st, out)
		}
	}
	replay := sign(cursor, cursorKey, "agt_first", now())
	nobody.ok("POST", "/v1/agent-key/renew", replay)
	nobody.ok("POST", "/v1/agent-key/renew", replay) // the same answer again, for a lost reply
	admin.ok("POST", "/v1/agents/renew", map[string]string{"id": cursor})
	if st, _ := nobody.do("POST", "/v1/agent-key/renew", replay); st != 401 {
		t.Fatal("an old renewal was replayed", st)
	}
	time.Sleep(2 * time.Millisecond)
	nobody.ok("POST", "/v1/agent-key/renew", sign(cursor, cursorKey, "agt_second", now()))
	if st, _ := ask(as("agt_second"), "customers-test"); st != 202 {
		t.Fatal(st)
	}

	// 4. A copied renewal key gives itself away: the agent is frozen and an incident opens.
	time.Sleep(2 * time.Millisecond)
	if st, _ := nobody.do("POST", "/v1/agent-key/renew", sign(cursor, cursorKey, "agt_thief", now())); st != 409 {
		t.Fatal("a second copy renewed", st)
	}
	if st, _ := as("agt_thief").do("GET", "/v1/catalog", nil); st != 401 {
		t.Fatal("the thief's key works")
	}
	if n := sql("SELECT count(*) FROM requests WHERE requester_id='" + cursor + "' AND state='cancelled'"); n != "1" {
		t.Fatal("freezing left a request open")
	}
	if st, _ := ask(as("agt_second"), "customers-test"); st != 423 {
		t.Fatal("a frozen agent asked", st)
	}
	if n := sql("SELECT count(*) FROM incidents WHERE kind='copied'"); n != "1" {
		t.Fatal("no incident")
	}

	// 5. Freezing one leaves the other alone. One administrator can end it.
	mine := as(s2.Tokens["claude"])
	if st, out := ask(mine, "orders-test"); st != 202 {
		t.Fatal(st, out)
	}
	admin.ok("POST", "/v1/agents/freeze", map[string]any{"id": claude})
	if st, _ := ask(mine, "orders-test"); st != 423 {
		t.Fatal(st)
	}
	admin.ok("POST", "/v1/agents/freeze", map[string]any{"id": claude, "off": true})
	if st, _ := admin.do("POST", "/v1/agents/freeze", map[string]any{"all": true, "off": true}); st != 422 {
		t.Fatal("everything was let go at once", st)
	}

	// 6. Limits only take away, and cannot be raced past.
	limits := func(b map[string]any) { t.Helper(); admin.ok("POST", "/v1/agents/"+claude+"/limits", b) }
	limits(map[string]any{"types": []string{"demo.service.deploy"}})
	if st, _ := ask(mine, "orders-test"); st != 403 {
		t.Fatal("an operation outside the limits", st)
	}
	cat, _ := json.Marshal(mine.ok("GET", "/v1/catalog", nil)["executors"])
	if strings.Contains(string(cat), "demo.database.delete") || !strings.Contains(string(cat), "demo.service.deploy") {
		t.Fatal("the agent is shown the wrong operations", string(cat))
	}
	limits(map[string]any{"accounts": []string{"sandbox:other"}})
	if st, _ := ask(mine, "orders-test"); st != 403 {
		t.Fatal("an account outside the limits", st)
	}
	had := sql("SELECT count(*) FROM requests WHERE requester_id='" + claude + "'")
	var n int
	fmt.Sscan(had, &n)
	limits(map[string]any{"per_day": n + 2})
	for range 10 {
		wg.Go(func() { ask(mine, "orders-test") })
	}
	wg.Wait()
	if got := sql("SELECT count(*) FROM requests WHERE requester_id='" + claude + "'"); got != fmt.Sprint(n+2) {
		t.Fatal(got, "requests instead of", n+2)
	}
	if sql("SELECT count(*) FROM evidence_log WHERE type='agent.limited'") == "0" {
		t.Fatal("no evidence of the refusals")
	}
	for _, b := range []map[string]any{{"per_day": -1}, {"money": -1}, {"types": []string{"nope"}}, {"accounts": []string{"a b"}}} {
		if st, _ := admin.do("POST", "/v1/agents/"+claude+"/limits", b); st != 422 {
			t.Error("a bad limit was saved", b, st)
		}
	}
	if a, _ := json.Marshal(admin.ok("GET", "/v1/agents/"+claude+"/activity", nil)); !strings.Contains(string(a), "agent.limited") || !strings.Contains(string(a), "request.created") || !strings.Contains(string(a), "agent.frozen") {
		t.Fatal("the activity is not complete")
	}
	// Refund money: a pretend computer offers Stripe, and nothing is ever approved.
	pub, key, _ := ed25519.GenerateKey(nil)
	pc := &computer{t: t, key: key, ran: map[string]int{}}
	jc, p64 := admin.ok("POST", "/v1/executors/invites", map[string]string{"name": "Shop"})["code"].(string), base64.StdEncoding.EncodeToString(pub)
	pc.id = admin.ok("POST", "/v1/executors/join", map[string]string{"code": jc, "public_key": p64, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, core.JoinMessage(jc, p64)))})["executor"].(string)
	pc.ok("POST", "/v1/executor/hello", map[string]any{"accounts": map[string][]string{"stripe:guardtest": {"stripe.payment.refund"}}, "trust_hash": "x", "trusted_keys": 1, "version": core.KeysVersion, "slack": false})
	limits(map[string]any{"money": 100})
	refund := func(amount string) int {
		st, out := mine.do("POST", "/v1/intents", map[string]any{"type": "stripe.payment.refund", "account": "stripe:guardtest", "parameters": map[string]string{"payment": "pi_1234567890", "amount": amount}, "justification": "x"})
		t.Log("refund", amount, st, out["error"])
		return st
	}
	if refund("100.01") != 403 || refund("60") != 202 || refund("40.01") != 403 || refund("40") != 202 || refund("0.01") != 403 {
		t.Fatal("the refund limit is not exact")
	}

	// 7. A schedule makes an old key stop by itself, and the agent renews it.
	admin.ok("POST", "/v1/agents/schedule", map[string]int{"days": 7})
	sql("UPDATE principals SET token_at=now()-interval '8 days' WHERE id='" + claude + "'")
	if st, _ := mine.do("GET", "/v1/catalog", nil); st != 401 {
		t.Fatal("a key older than the schedule works", st)
	}
	cli("check")
	if read().Tokens["claude"] == s2.Tokens["claude"] {
		t.Fatal("not renewed")
	}
	admin.ok("POST", "/v1/agents/schedule", map[string]int{"days": 0})

	// 8. The key gate on a person's own computer: frozen from the dashboard within moments.
	khome := t.TempDir()
	kenv := []string{"WORLO_KEYS_HOME=" + khome}
	join := admin.ok("POST", "/v1/executors/invites", map[string]string{"name": "Bot Mac"})["code"].(string)
	runBin(t, kenv, "executor", "join", "--url", control, "--code", join, "--no-service", "--with-agents")
	start(t, kenv, "executor", "run")
	paste := exec.Command(bin("executor"), "gate", "key", "stripe")
	paste.Env, paste.Stdin = append(os.Environ(), kenv...), strings.NewReader("rk_test_"+strings.Repeat("a", 24)+"\n")
	if b, err := paste.CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	if b, err := func() ([]byte, error) {
		c := exec.Command(bin("executor"), "gate", "key", "stripe")
		c.Env, c.Stdin = append(os.Environ(), kenv...), strings.NewReader("sk_live_"+strings.Repeat("a", 24)+"\n")
		return c.CombinedOutput()
	}(); err == nil {
		t.Fatal("a key with full access was accepted", string(b))
	}
	botKey := find(t, runBin(t, kenv, "executor", "gate", "add", "billing", "stripe", "--read", "/v1/invoices", "--write", "/v1/invoiceitems", "--money", "5000", "--currency", "usd"), `Key:\s+(\S+)`)
	// Over the money limit on purpose, so nothing ever leaves this computer.
	call := func(key string) int {
		r, _ := http.NewRequest("POST", "http://127.0.0.1:7411/stripe/v1/invoiceitems", bytes.NewReader([]byte("amount=5001&currency=usd")))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); strings.Contains(string(b), "rk_test") {
			t.Fatal("the gate gave the real key away")
		}
		return res.StatusCode
	}
	waitFor := func(key string, want int) {
		t.Helper()
		began, got := time.Now(), 0
		for time.Since(began) < 25*time.Second {
			if got = call(key); got == want {
				t.Logf("the gate answered %d after %v", want, time.Since(began).Round(time.Millisecond))
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the gate answers", got, "instead of", want)
	}
	waitFor(botKey, 403)
	var bot map[string]any
	for range 100 {
		for _, b := range admin.ok("GET", "/v1/agents", nil)["bots"].([]any) {
			bot = b.(map[string]any)
		}
		if bot != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b, _ := json.Marshal(bot); bot == nil || strings.Contains(string(b), "wbot_") || strings.Contains(string(b), "rk_") {
		t.Fatal("wrong things are known about the bot", string(b))
	}
	if dump, _ := exec.Command("pg_dump", db).Output(); len(dump) < 1000 || strings.Contains(string(dump), "rk_test_aaaa") || strings.Contains(string(dump), botKey) || strings.Contains(string(dump), read().Tokens["claude"]) || strings.Contains(string(dump), read().Renew["claude"].Key) {
		t.Fatal("a key reached the server's database")
	}
	admin.ok("POST", "/v1/agents/freeze", map[string]any{"computer": bot["computer_id"], "bot": "billing"})
	waitFor(botKey, 423)
	admin.ok("POST", "/v1/agents/freeze", map[string]any{"computer": bot["computer_id"], "bot": "billing", "off": true})
	waitFor(botKey, 403)
	stop := admin.ok("POST", "/v1/stop", map[string]string{"reason": "Drill"})
	waitFor(botKey, 423)
	t.Log(stop)
	sql("UPDATE stops SET lifted_at=now()")
	renewed := find(t, runBin(t, kenv, "executor", "gate", "renew", "all"), `Key:\s+(\S+)`)
	waitFor(botKey, 401)
	waitFor(renewed, 403)
	admin.ok("POST", "/v1/agents/freeze", map[string]any{"all": true})
	waitFor(renewed, 423)
	runBin(t, kenv, "executor", "gate", "remove", "billing")
	waitFor(renewed, 0)
	if n := strings.TrimSpace(runBin(t, cenv, "control", "evidence-verify")); !strings.Contains(n, "intact") {
		t.Fatal(n)
	}
}
