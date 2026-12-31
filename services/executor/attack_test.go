package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"countersign/packages/catalog"
	"countersign/packages/core"
	"countersign/packages/softkey"
)

// counted stands in for a provider and counts what would have run.
type counted struct {
	ran   int
	facts string
}

func (c *counted) Inspect(context.Context, string, map[string]string) (map[string]string, error) {
	return map[string]string{"Seen": c.facts}, nil
}
func (c *counted) Execute(context.Context, string, map[string]string) (string, error) {
	c.ran++
	return "done", nil
}

func examples(op catalog.Operation) map[string]string {
	p := map[string]string{}
	for _, x := range op.Parameters {
		p[x.Name] = x.Example
	}
	return p
}

// another changes one value to a different one that is just as valid.
func another(typ string, p map[string]string) map[string]string {
	op := catalog.All[typ]
	for _, x := range op.Parameters {
		q := examples(op)
		q[x.Name] = "orders-other"
		if _, err := catalog.Validate(typ, q); err == nil {
			return q
		}
		for i := len(x.Example) - 1; i >= 0; i-- {
			for _, c := range "abcdefABCDEF0123456789" {
				q := examples(op)
				q[x.Name] = x.Example[:i] + string(c) + x.Example[i+1:]
				if _, err := catalog.Validate(typ, q); err == nil && q[x.Name] != p[x.Name] {
					return q
				}
			}
		}
	}
	return nil
}

// Every operation is attacked in the same ways, by a server that lies about everything.
func TestNoOperationRunsForAnAttacker(t *testing.T) {
	for typ, op := range catalog.All {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			need := int64(2)
			if op.Reversible {
				need = 1
			}
			account, p := op.Provider+":test", &counted{facts: "one"}
			carol := softkey.New(approver)
			trust := []core.TrustedKey{}
			for name, k := range map[string]*softkey.Key{"bob": g.bob, "carol": carol} {
				trust = append(trust, core.TrustedKey{Person: name, Name: name, CredentialID: k.ID(), PublicKey: k.PublicKey, Groups: []string{"approvers"}})
			}
			if err := saveTrust(g.x.dir, trust); err != nil {
				t.Fatal(err)
			}
			g.x.cfg.Rules = map[string]core.Rule{typ: {MinApprovals: need, Groups: []string{"approvers"}}}
			g.x.cfg.Accounts = map[string]AccountCfg{account: {Provider: op.Provider}}
			g.x.providers = map[string]Provider{account: p}

			envelope := func() core.Envelope {
				e := g.envelope()
				e.Type, e.TypeVersion, e.Account, e.Parameters = typ, op.Version, account, examples(op)
				e.Target, e.Approvals = map[string]string{"Seen": "one"}, need
				return e
			}
			sign := func(e core.Envelope, verdict string, keys map[string]*softkey.Key) Work {
				raw, d, _ := e.Seal()
				w := Work{Kind: "execute", RequestID: "req_1", PermitID: "prm_1", Envelope: string(raw)}
				for name, k := range keys {
					w.Approvals = append(w.Approvals, core.Approval{Person: name, Verdict: "approve", Assertion: k.Sign(verdict, d)})
				}
				return w
			}
			both := map[string]*softkey.Key{"bob": g.bob, "carol": carol}
			hacker := softkey.New(approver)
			good := sign(envelope(), "approve", both)
			attack := map[string]Work{
				"nobody approved":              sign(envelope(), "approve", nil),
				"signed by the hacker":         sign(envelope(), "approve", map[string]*softkey.Key{"bob": hacker, "carol": hacker}),
				"the hacker as a new approver": sign(envelope(), "approve", map[string]*softkey.Key{"mallory": hacker, "eve": hacker}),
				"denials shown as approvals":   sign(envelope(), "deny", both),
				"sign-ins shown as approvals":  sign(envelope(), "signin", both),
			}
			change := func(name string, f func(*core.Envelope)) {
				e := envelope()
				f(&e)
				attack[name] = sign(e, "approve", both)
			}
			change("an old approval", func(e *core.Envelope) { e.ExecuteBy = core.Stamp(time.Now().Add(-time.Second)) })
			change("another company", func(e *core.Envelope) { e.Org = "org_b" })
			change("another computer", func(e *core.Envelope) { e.Executor = "exe_x" })
			change("another account", func(e *core.Envelope) { e.Account = op.Provider + ":other" })
			change("approvers shown something false", func(e *core.Envelope) { e.Target["Seen"] = "harmless" })
			change("the approver asked for it", func(e *core.Envelope) { e.Requester.Person = "bob"; e.Approvals = 2 })
			change("a value no rule allows", func(e *core.Envelope) { e.Parameters[op.Parameters[0].Name] = "../x" })
			// Approvals for one thing, moved onto another.
			q := another(typ, examples(op))
			if q == nil {
				t.Fatal("no second value found")
			}
			e := envelope()
			e.Parameters = q
			moved := sign(e, "approve", nil)
			moved.Approvals = good.Approvals
			attack["approvals moved to another target"] = moved
			if need == 2 {
				attack["one approval where two are needed"] = sign(envelope(), "approve", map[string]*softkey.Key{"bob": g.bob})
				twice := sign(envelope(), "approve", map[string]*softkey.Key{"bob": g.bob})
				twice.Approvals = append(twice.Approvals, twice.Approvals[0])
				attack["the same approver twice"] = twice
				e := envelope()
				e.Approvals = 1
				attack["a server that asks for fewer approvals"] = sign(e, "approve", map[string]*softkey.Key{"bob": g.bob})
			}
			for name, w := range attack {
				before := len(g.receipts)
				if err := g.x.handle(context.Background(), w); err != nil {
					t.Fatal(name, err)
				}
				if p.ran != 0 {
					t.Fatal("it ran:", name)
				}
				if len(g.receipts) != before+1 || g.receipts[before].State != "refused" {
					t.Fatal("not refused:", name, g.receipts[before:])
				}
			}
			// The real approval runs it once, and never again.
			for range 3 {
				if err := g.x.handle(context.Background(), good); err != nil {
					t.Fatal(err)
				}
			}
			if last := g.receipts[len(g.receipts)-1]; p.ran != 1 || last.State != "succeeded" {
				t.Fatal("a real approval ran", p.ran, "times:", last)
			}
		})
	}
}

// Nothing that could change the meaning of an address or a query gets through. A
// leading dash is allowed, because GitHub, AWS and Azure allow it in names and
// no value is ever put on a command line.
func TestEveryFieldRefusesTricks(t *testing.T) {
	n := 0
	for typ, op := range catalog.All {
		if _, err := catalog.Validate(typ, examples(op)); err != nil {
			t.Error(typ, "refuses its own example", err)
		}
		for _, x := range op.Parameters {
			v := x.Example
			for _, bad := range []string{"", " ", v + " ", " " + v, v + "\n", v + "\x00", v + "\r\nHost: evil", "../" + v, v + "/../x", v + "?a=b", v + "#x", v + "&a=b", v + "%2e%2e", v + "%0a",
				v + ";id", v + "|id", "$(id)", "`id`", v + "' OR '1'='1", v + `"; DROP TABLE x;--`, "<script>alert(1)</script>", `{"$ne":""}`, "\u202e" + v, v + "\u200b", strings.Repeat("a", 5000)} {
				p := examples(op)
				p[x.Name] = bad
				if n++; true {
					if _, err := catalog.Validate(typ, p); err == nil {
						t.Errorf("%s %s accepts %q", typ, x.Name, bad)
					}
				}
			}
		}
		p := examples(op)
		p["extra"] = "1"
		if _, err := catalog.Validate(typ, p); err == nil {
			t.Error(typ, "accepts an extra field")
		}
	}
	t.Log(n, "tricks tried")
}

func TestAWSBucketsAndRoles(t *testing.T) {
	account, full, writes := "123456789012", false, []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body, q := string(b), r.URL.Query()
		has := func(s string) bool { return strings.Contains(body, "Action="+s+"&") }
		if strings.HasPrefix(r.URL.Path, "/old-exports") && r.Header.Get("X-Amz-Expected-Bucket-Owner") != account {
			t.Error("the owner of the bucket was not checked", r.Method, r.URL)
		}
		switch {
		case has("GetCallerIdentity"):
			w.Write([]byte(`<GetCallerIdentityResponse><GetCallerIdentityResult><Account>` + account + `</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`))
		case has("GetRole"):
			w.Write([]byte(`<GetRoleResponse><GetRoleResult><Role><RoleId>AROA1</RoleId><RoleName>deploy-bot</RoleName></Role></GetRoleResult></GetRoleResponse>`))
		case has("GetPolicy"):
			w.Write([]byte(`<GetPolicyResponse><GetPolicyResult><Policy><PolicyName>ReadOnlyAccess</PolicyName><DefaultVersionId>v9</DefaultVersionId></Policy></GetPolicyResult></GetPolicyResponse>`))
		case has("AttachRolePolicy"):
			writes = append(writes, body)
			w.Write([]byte(`<AttachRolePolicyResponse/>`))
		case r.Method == "DELETE":
			writes = append(writes, r.URL.Path)
			w.WriteHeader(204)
		case r.Method == "HEAD":
		case q.Has("versions"):
			if full {
				w.Write([]byte(`<ListVersionsResult><Version><Key>a</Key><VersionId>1</VersionId></Version></ListVersionsResult>`))
				return
			}
			w.Write([]byte(`<ListVersionsResult></ListVersionsResult>`))
		case q.Has("versioning"):
			w.Write([]byte(`<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`))
		default:
			t.Error("unexpected call", r.Method, r.URL, body)
		}
	}))
	defer srv.Close()
	a, err := newAWS(account, "")
	if err != nil {
		t.Fatal(err)
	}
	a.load = func(context.Context, string) (aws.Config, error) {
		return aws.Config{Region: "ap-south-1", BaseEndpoint: aws.String(srv.URL), RetryMaxAttempts: 1, Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")}, nil
	}
	ctx := context.Background()
	bucket := map[string]string{"region": "ap-south-1", "bucket": "old-exports"}
	if f, err := a.Inspect(ctx, "aws.s3.delete_bucket", bucket); err != nil || f["Contents"] != "empty" || f["Versioning"] != "on" {
		t.Fatal(f, err)
	}
	if _, err := a.Execute(ctx, "aws.s3.delete_bucket", bucket); err != nil {
		t.Fatal(err)
	}
	full = true
	if _, err := a.Inspect(ctx, "aws.s3.delete_bucket", bucket); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatal("a bucket with files in it was accepted", err)
	}
	role := map[string]string{"role_name": "deploy-bot", "policy_arn": "arn:aws:iam::aws:policy/ReadOnlyAccess"}
	if f, err := a.Inspect(ctx, "aws.iam.attach_role_policy", role); err != nil || f["Role ID"] != "AROA1" || f["Policy version"] != "v9" {
		t.Fatal(f, err)
	}
	if _, err := a.Execute(ctx, "aws.iam.attach_role_policy", role); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 2 || writes[0] != "/old-exports" || !strings.Contains(writes[1], "RoleName=deploy-bot") || !strings.Contains(writes[1], "ReadOnlyAccess") {
		t.Fatal(writes)
	}
	other := account
	account = "999999999999"
	for op, p := range map[string]map[string]string{"aws.s3.delete_bucket": bucket, "aws.iam.attach_role_policy": role} {
		if _, err := a.Execute(ctx, op, p); err == nil || len(writes) != 2 {
			t.Fatal("ran in the wrong account", op)
		}
	}
	account = other
}
