package core_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"countersign/packages/core"
	"countersign/packages/softkey"
)

var site = core.Site{Origin: "https://approve.example.com", RPID: "approve.example.com"}
var now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

func envelope() core.Envelope {
	return core.Envelope{V: 1, Org: "org", Executor: "exe", Type: "demo.database.delete", TypeVersion: 1, Account: "sandbox:demo",
		Parameters: map[string]string{"database": "orders-test"}, Target: map[string]string{"rows": "10"},
		Requester: core.Requester{Person: "alice", Agent: "bot"}, Justification: "clean up — naïve \u202e test", PolicyVersion: "p1",
		Approvals: 1, Groups: []string{"approvers"}, Nonce: "n", CreatedAt: core.Stamp(now), DecideBy: core.Stamp(now.Add(5 * time.Minute)), ExecuteBy: core.Stamp(now.Add(10 * time.Minute))}
}

func trusted(person string, k *softkey.Key, groups ...string) core.TrustedKey {
	return core.TrustedKey{Person: person, Name: person, CredentialID: k.ID(), PublicKey: k.PublicKey, Groups: groups}
}

func TestAuthorize(t *testing.T) {
	bob, carol, eve := softkey.New(site), softkey.New(site), softkey.New(site)
	alice := softkey.New(site)
	phish := softkey.New(core.Site{Origin: "https://control.example.com", RPID: site.RPID})
	keys := []core.TrustedKey{trusted("bob", bob, "approvers"), trusted("carol", carol, "approvers"), trusted("alice", alice, "approvers"),
		trusted("dave", phish, "approvers"), trusted("erin", eve, "guests")}
	rule := core.Rule{MinApprovals: 1, Groups: []string{"approvers"}}
	_, digest, _ := envelope().Seal()
	ok := func(p string, k *softkey.Key) core.Approval {
		return core.Approval{Person: p, Verdict: "approve", Assertion: k.Sign("approve", digest)}
	}
	two := core.Rule{MinApprovals: 2, Groups: rule.Groups}
	cases := []struct {
		name string
		a    []core.Approval
		r    core.Rule
		at   time.Time
		want string
	}{
		{"valid", []core.Approval{ok("bob", bob)}, rule, now, ""},
		{"two people", []core.Approval{ok("bob", bob), ok("carol", carol)}, two, now, ""},
		{"none", nil, rule, now, "0 of 1"},
		{"same person twice", []core.Approval{ok("bob", bob), ok("bob", bob)}, two, now, "1 of 2"},
		{"control asks for fewer than local rule", []core.Approval{ok("bob", bob)}, two, now, "1 of 2"},
		{"requester approves self", []core.Approval{ok("alice", alice)}, rule, now, "own request"},
		{"stolen name, own key", []core.Approval{ok("bob", eve)}, rule, now, "does not trust"},
		{"made on the control site", []core.Approval{ok("dave", phish)}, rule, now, "another site"},
		{"wrong group", []core.Approval{ok("erin", eve)}, rule, now, "group"},
		{"expired", []core.Approval{ok("bob", bob)}, rule, now.Add(10 * time.Minute), "expired"},
		{"denial relabelled as approval", []core.Approval{{Person: "bob", Verdict: "approve", Assertion: bob.Sign("deny", digest)}}, rule, now, "something else"},
		{"sign-in reused as approval", []core.Approval{{Person: "bob", Verdict: "approve", Assertion: bob.Sign("signin", digest)}}, rule, now, "something else"},
		{"approval of another operation", []core.Approval{{Person: "bob", Verdict: "approve", Assertion: bob.Sign("approve", strings.Repeat("0", 64))}}, rule, now, "something else"},
	}
	for _, c := range cases {
		err := core.Authorize(envelope(), digest, c.a, keys, c.r, site, c.at)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	bad := ok("bob", bob)
	bad.Assertion.Signature = ok("bob", bob).Assertion.Signature[:20]
	if core.Authorize(envelope(), digest, []core.Approval{bad}, keys, rule, site, now) == nil {
		t.Error("broken signature accepted")
	}
}

func TestEnvelopeRejectsTampering(t *testing.T) {
	raw, digest, err := envelope().Seal()
	if err != nil {
		t.Fatal(err)
	}
	if _, d, err := core.OpenEnvelope(raw); err != nil || d != digest {
		t.Fatal(err)
	}
	s := string(raw)
	for name, x := range map[string]string{
		"space":         strings.Replace(s, ",", ", ", 1),
		"duplicate key": strings.Replace(s, `"v":1`, `"v":1,"v":1`, 1),
		"unknown field": strings.Replace(s, `"v":1`, `"v":1,"zz":1`, 1),
		"case variant":  strings.Replace(s, `"org":`, `"Org":`, 1),
		"missing field": strings.Replace(s, `"nonce":"n",`, ``, 1),
		"bad parameter": strings.Replace(s, "orders-test", "../orders", 1),
		"float":         strings.Replace(s, `"v":1`, `"v":1.0`, 1),
		"trailing":      s + "{}",
	} {
		if x == s {
			t.Fatalf("%s: case did not change the input", name)
		}
		if _, _, err := core.OpenEnvelope([]byte(x)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEnrolment(t *testing.T) {
	k := softkey.New(site)
	if err := core.CheckEnrolment(k.PublicKey, k.Enrol("x"), "x", site); err != nil {
		t.Fatal(err)
	}
	if core.CheckEnrolment(k.PublicKey, k.Enrol("x"), "y", site) == nil {
		t.Fatal("wrong nonce accepted")
	}
}

// Vectors shared with the TypeScript implementation on the approval page.
func TestVectors(t *testing.T) {
	b, err := os.ReadFile("vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []struct{ Input, Canonical, Digest, Approve string }
	if err := json.Unmarshal(b, &vs); err != nil {
		t.Fatal(err)
	}
	for i, v := range vs {
		c, err := core.Canonicalize([]byte(v.Input))
		if err != nil || string(c) != v.Canonical || core.Digest(c) != v.Digest || core.B64.EncodeToString(core.Challenge("approve", v.Digest)) != v.Approve {
			t.Errorf("vector %d: %s %s %s %v", i, c, core.Digest(c), core.B64.EncodeToString(core.Challenge("approve", core.Digest(c))), err)
		}
	}
}
