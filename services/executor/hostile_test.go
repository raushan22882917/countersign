package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"countersign/packages/core"
	"countersign/packages/softkey"
)

var approver = core.Site{Origin: "https://approve.example.com", RPID: "approve.example.com"}

// rig is an executor whose control server is fully controlled by the test.
type rig struct {
	x        *Executor
	bob      *softkey.Key
	receipts []core.Receipt
}

func newRig(t *testing.T) *rig {
	g := &rig{bob: softkey.New(approver)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/receipts") {
			var in struct{ Receipt string }
			var rc core.Receipt
			json.Unmarshal(b, &in)
			json.Unmarshal([]byte(in.Receipt), &rc)
			g.receipts = append(g.receipts, rc)
		}
		w.Write([]byte(`{"ok":true}`)) // a hostile server happily redeems anything
	}))
	t.Cleanup(srv.Close)
	cfg := Config{ControlURL: srv.URL, Org: "org_a", Approver: approver,
		Rules:    map[string]core.Rule{"demo.database.delete": {MinApprovals: 1, Groups: []string{"approvers"}}},
		Accounts: map[string]AccountCfg{"sandbox:demo": {Provider: "sandbox"}}}
	dir := t.TempDir()
	if err := saveTrust(dir, []core.TrustedKey{{Person: "bob", Name: "Bob", CredentialID: g.bob.ID(), PublicKey: g.bob.PublicKey, Groups: []string{"approvers"}}}); err != nil {
		t.Fatal(err)
	}
	var err error
	if g.x, err = NewExecutor(cfg, dir); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *rig) envelope() core.Envelope {
	now := time.Now()
	return core.Envelope{V: 1, Org: "org_a", Executor: g.x.id, Type: "demo.database.delete", TypeVersion: 1, Account: "sandbox:demo",
		Parameters: map[string]string{"database": "orders-test"}, Target: map[string]string{"Size": "12 GB", "Used by": "checkout"},
		Requester: core.Requester{Person: "alice"}, Justification: "x", PolicyVersion: "p", Approvals: 1, Groups: []string{"approvers"}, Nonce: "n",
		CreatedAt: core.Stamp(now), DecideBy: core.Stamp(now.Add(time.Minute)), ExecuteBy: core.Stamp(now.Add(2 * time.Minute))}
}

func (g *rig) work(e core.Envelope, k *softkey.Key, verdict string) Work {
	raw, d, _ := e.Seal()
	return Work{Kind: "execute", RequestID: "req_1", PermitID: "prm_1", Envelope: string(raw), Approvals: []core.Approval{{Person: "bob", Verdict: "approve", Assertion: k.Sign(verdict, d)}}}
}

func (g *rig) exists(db string) bool {
	st, _ := g.x.providers["sandbox:demo"].(*Sandbox).load()
	_, ok := st.Databases[db]
	return ok
}

func TestHostileControlServerCannotRunAnything(t *testing.T) {
	cases := map[string]func(g *rig) Work{
		"no approvals": func(g *rig) Work { w := g.work(g.envelope(), g.bob, "approve"); w.Approvals = nil; return w },
		"signed by attacker's key": func(g *rig) Work {
			return g.work(g.envelope(), softkey.New(approver), "approve")
		},
		"denial presented as approval":  func(g *rig) Work { return g.work(g.envelope(), g.bob, "deny") },
		"sign-in presented as approval": func(g *rig) Work { return g.work(g.envelope(), g.bob, "signin") },
		"target swapped after approval": func(g *rig) Work {
			w := g.work(g.envelope(), g.bob, "approve")
			w.Envelope = strings.Replace(w.Envelope, `"database":"orders-test"`, `"database":"customers-test"`, 1)
			return w
		},
		"approver shown false facts": func(g *rig) Work {
			e := g.envelope()
			e.Target["Used by"] = "nothing"
			return g.work(e, g.bob, "approve")
		},
		"another organisation": func(g *rig) Work { e := g.envelope(); e.Org = "org_b"; return g.work(e, g.bob, "approve") },
		"another executor":     func(g *rig) Work { e := g.envelope(); e.Executor = "exe_x"; return g.work(e, g.bob, "approve") },
		"expired": func(g *rig) Work {
			e := g.envelope()
			e.ExecuteBy = core.Stamp(time.Now().Add(-time.Second))
			return g.work(e, g.bob, "approve")
		},
		"operation without a local rule": func(g *rig) Work {
			e := g.envelope()
			e.Type, e.Parameters, e.Target = "demo.service.deploy", map[string]string{"service": "checkout", "version": "9"}, map[string]string{"Current version": "2.3.1"}
			return g.work(e, g.bob, "approve")
		},
		"requester approves own request": func(g *rig) Work { e := g.envelope(); e.Requester.Person = "bob"; return g.work(e, g.bob, "approve") },
		"garbage envelope":               func(g *rig) Work { w := g.work(g.envelope(), g.bob, "approve"); w.Envelope = "{}"; return w },
	}
	for name, make := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			if err := g.x.handle(context.Background(), make(g)); err != nil {
				t.Fatal(err)
			}
			if !g.exists("orders-test") || !g.exists("customers-test") {
				t.Fatal("the operation ran")
			}
			if len(g.receipts) != 1 || g.receipts[0].State != "refused" {
				t.Fatalf("receipts: %+v", g.receipts)
			}
			t.Log(g.receipts[0].Detail)
		})
	}
}

func TestValidApprovalRunsExactlyOnce(t *testing.T) {
	g := newRig(t)
	w := g.work(g.envelope(), g.bob, "approve")
	ctx := context.Background()
	if err := g.x.handle(ctx, w); err != nil || g.exists("orders-test") {
		t.Fatal("valid approval did not run", err)
	}
	// Put the database back, then replay the same approval, also after a restart.
	if err := writeFile(g.x.dir+"/sandbox.json", []byte(sandboxSeed)); err != nil {
		t.Fatal(err)
	}
	g.x.handle(ctx, w)
	again, err := NewExecutor(g.x.cfg, g.x.dir)
	if err != nil {
		t.Fatal(err)
	}
	again.handle(ctx, w)
	if !g.exists("orders-test") {
		t.Fatal("a used approval ran again")
	}
	if len(g.receipts) != 1 || g.receipts[0].State != "succeeded" {
		t.Fatalf("receipts: %+v", g.receipts)
	}
}

func TestCrashDuringOperationIsUnknownAndNeverRepeated(t *testing.T) {
	g := newRig(t)
	w := g.work(g.envelope(), g.bob, "approve")
	if err := g.x.ledger.Start(core.Digest([]byte(w.Envelope)), "req_1"); err != nil {
		t.Fatal(err)
	}
	again, err := NewExecutor(g.x.cfg, g.x.dir)
	if err != nil {
		t.Fatal(err)
	}
	again.recoverStarted()
	again.deliver(context.Background())
	again.handle(context.Background(), w)
	if !g.exists("orders-test") || len(g.receipts) != 1 || g.receipts[0].State != "unknown" {
		t.Fatalf("receipts: %+v", g.receipts)
	}
}

func TestDamagedLedgerStopsStartup(t *testing.T) {
	g := newRig(t)
	writeFile(g.x.dir+"/ledger.json", []byte("{"))
	if _, err := NewExecutor(g.x.cfg, g.x.dir); err == nil {
		t.Fatal("started with a damaged ledger")
	}
}
