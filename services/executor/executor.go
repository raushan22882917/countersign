package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

const version = core.KeysVersion

type Executor struct {
	cfg       Config
	dir       string
	key       ed25519.PrivateKey
	id        string
	ledger    *Ledger
	providers map[string]Provider
	http      *http.Client
	stale     func() bool // the settings changed, so stop at the next quiet moment
	greeted   func(error) // called after each hello
	healthNow *core.Health
	healthAt  time.Time
	gate      *Gate // only on a user's own computer
}

func NewExecutor(cfg Config, dir string) (*Executor, error) {
	key, err := loadKey(dir)
	if err != nil {
		return nil, err
	}
	l, err := openLedger(dir)
	if err != nil {
		return nil, fmt.Errorf("the ledger is damaged, refusing to start: %w", err)
	}
	h := sha256.Sum256(key.Public().(ed25519.PublicKey))
	x := &Executor{cfg: cfg, dir: dir, key: key, id: "exe_" + hex.EncodeToString(h[:10]), ledger: l, providers: map[string]Provider{}, http: &http.Client{Timeout: 40 * time.Second}}
	for name, a := range cfg.Accounts {
		if x.providers[name], err = openProvider(a, dir); err != nil {
			return nil, fmt.Errorf("account %s: %w", name, err)
		}
	}
	return x, nil
}

func (x *Executor) PublicKey() string {
	return base64.StdEncoding.EncodeToString(x.key.Public().(ed25519.PublicKey))
}

func (x *Executor) call(ctx context.Context, method, uri string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(x.cfg.ControlURL, "/")+uri, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts, nonce := fmt.Sprint(time.Now().Unix()), rand.Text()
	req.Header.Set("X-Executor", x.id)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(x.key, core.ExecutorMessage(method, uri, ts, nonce, body))))
	res, err := x.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		json.Unmarshal(b, &e)
		return fmt.Errorf("control server answered %d: %s", res.StatusCode, e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// allowed lists the operations that have both a connected account and a rule.
func (x *Executor) allowed() map[string][]string {
	out := map[string][]string{}
	for name, a := range x.cfg.Accounts {
		out[name] = []string{}
		for t, op := range catalog.All {
			if _, ok := x.cfg.Rules[t]; ok && op.Provider == a.Provider {
				out[name] = append(out[name], t)
			}
		}
		slices.Sort(out[name])
	}
	return out
}

func (x *Executor) hello(ctx context.Context) error {
	t, err := loadTrust(x.dir)
	if err != nil {
		return err
	}
	var out struct{ Org string }
	say := map[string]any{"accounts": x.allowed(), "trust_hash": trustHash(t), "trusted_keys": len(t), "version": version, "slack": x.cfg.SlackFile != ""}
	if h := x.health(ctx); h != nil {
		say["health"] = h
	}
	if x.gate != nil {
		say["bots"] = x.gate.bots()
	}
	if err := x.call(ctx, "POST", "/v1/executor/hello", say, &out); err != nil {
		return err
	}
	if out.Org != x.cfg.Org {
		return fmt.Errorf("this control server belongs to another organisation (%s)", out.Org)
	}
	return nil
}

type Work struct {
	Kind       string            `json:"kind"`
	RequestID  string            `json:"request_id"`
	PermitID   string            `json:"permit_id"`
	Type       string            `json:"type"`
	Account    string            `json:"account"`
	Parameters map[string]string `json:"parameters"`
	Envelope   string            `json:"envelope"`
	Approvals  []core.Approval   `json:"approvals"`
	Frozen     []string          `json:"frozen"` // bots the gate must refuse
}

func (x *Executor) Run(ctx context.Context) error {
	x.recoverStarted()
	var lastHello time.Time
	wait := time.Second
	for ctx.Err() == nil && (x.stale == nil || !x.stale()) {
		err := func() error {
			if time.Since(lastHello) > 25*time.Second {
				err := x.hello(ctx)
				if x.greeted != nil {
					x.greeted(err)
				}
				if err != nil {
					return err
				}
				lastHello = time.Now()
			}
			x.deliver(ctx)
			var w Work
			if err := x.poll(ctx, &w); err != nil {
				return err
			}
			return x.handle(ctx, w)
		}()
		if err != nil && ctx.Err() == nil && (x.stale == nil || !x.stale()) {
			slog.Warn("retrying", "err", err)
			select {
			case <-time.After(wait):
			case <-ctx.Done():
			}
			wait = min(wait*2, 30*time.Second)
			continue
		}
		wait = time.Second
	}
	return nil
}

// poll waits for work. New settings cut only the waiting short, never an operation.
func (x *Executor) poll(ctx context.Context, w *Work) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if x.stale != nil {
		go func() {
			for t := time.NewTicker(time.Second); ; {
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
					if x.stale() {
						cancel()
					}
				}
			}
		}()
	}
	uri := "/v1/executor/work?wait=20"
	if x.gate != nil {
		if x.gate.fresh() { // a gate that just started is closed until it knows what is frozen
			uri = "/v1/executor/work?wait=0"
		}
		uri += "&gate=" + url.QueryEscape(x.gate.frozenList())
	}
	if err := x.call(ctx, "GET", uri, nil, w); err != nil {
		return err
	}
	// Any other answer means the list of frozen bots is still right.
	if x.gate != nil && w.Kind != "gate" {
		x.gate.contact()
	}
	return nil
}

func (x *Executor) handle(ctx context.Context, w Work) error {
	switch w.Kind {
	case "none":
		return nil
	case "gate":
		if x.gate != nil {
			x.gate.freeze(w.Frozen)
		}
		return nil
	case "inspect":
		facts, err := x.inspect(ctx, w.Account, w.Type, w.Parameters)
		in := map[string]any{"request_id": w.RequestID, "facts": facts, "error": ""}
		if err != nil {
			in["error"] = err.Error()
		}
		if e := x.call(ctx, "POST", "/v1/executor/inspections", in, nil); e != nil || err != nil {
			return e
		}
		x.tellSlack(ctx, w)
		return nil
	case "execute":
		return x.execute(ctx, w)
	}
	return fmt.Errorf("unknown work %q", w.Kind)
}

func (x *Executor) inspect(ctx context.Context, account, op string, p map[string]string) (map[string]string, error) {
	if _, err := catalog.Validate(op, p); err != nil {
		return nil, err
	}
	if !slices.Contains(x.allowed()[account], op) {
		return nil, errors.New("this executor is not set up for that operation")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return x.providers[account].Inspect(ctx, op, p)
}

// check decides, from local knowledge only, whether this work may run.
func (x *Executor) check(ctx context.Context, w Work) (core.Envelope, string, error) {
	e, digest, err := core.OpenEnvelope([]byte(w.Envelope))
	if err != nil {
		return e, core.Digest([]byte(w.Envelope)), fmt.Errorf("invalid envelope: %w", err)
	}
	if e.Org != x.cfg.Org || e.Executor != x.id {
		return e, digest, errors.New("the approval is for another executor")
	}
	if x.ledger.Used(digest) {
		return e, digest, errors.New("this approval was already used")
	}
	rule, ok := x.cfg.Rules[e.Type]
	if !ok {
		return e, digest, errors.New("this executor has no rule for that operation")
	}
	trust, err := loadTrust(x.dir)
	if err != nil {
		return e, digest, errors.New("the list of trusted approvers cannot be read")
	}
	if err := core.Authorize(e, digest, w.Approvals, trust, rule, x.cfg.Approver, time.Now()); err != nil {
		return e, digest, err
	}
	facts, err := x.inspect(ctx, e.Account, e.Type, e.Parameters)
	if err != nil {
		return e, digest, fmt.Errorf("the target could not be read again: %w", err)
	}
	if !maps.Equal(facts, e.Target) {
		return e, digest, errors.New("the target changed after it was approved")
	}
	return e, digest, nil
}

func (x *Executor) execute(ctx context.Context, w Work) error {
	e, digest, err := x.check(ctx, w)
	if err != nil {
		if x.ledger.Used(digest) {
			return nil // finished earlier; its receipt is delivered separately
		}
		slog.Warn("refused", "request", w.RequestID, "reason", err)
		r, sig := x.sign(core.Receipt{RequestID: w.RequestID, Digest: digest, State: "refused", Detail: err.Error()})
		return x.call(ctx, "POST", "/v1/executor/receipts", map[string]string{"receipt": r, "signature": sig}, nil)
	}
	if err := x.call(ctx, "POST", "/v1/permits/"+w.PermitID+"/redeem", nil, nil); err != nil {
		return err
	}
	if err := x.ledger.Start(digest, w.RequestID); err != nil {
		return err
	}
	// Finish even if the process is asked to stop now.
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	detail, err := x.providers[e.Account].Execute(run, e.Type, e.Parameters)
	state := "succeeded"
	if errors.Is(err, errUnknown) {
		state, detail = "unknown", err.Error()
	} else if err != nil {
		state, detail = "failed", err.Error()
	}
	slog.Info("finished", "request", w.RequestID, "type", e.Type, "state", state)
	r, sig := x.sign(core.Receipt{RequestID: w.RequestID, Digest: digest, State: state, Detail: detail})
	if err := x.ledger.Update(digest, func(n *Entry) { n.Receipt, n.Signature = r, sig }); err != nil {
		return err
	}
	x.deliver(run)
	return nil
}

func (x *Executor) sign(r core.Receipt) (string, string) {
	r.FinishedAt = core.Stamp(time.Now())
	b, _ := core.Canonical(r)
	return string(b), base64.StdEncoding.EncodeToString(ed25519.Sign(x.key, append([]byte("countersign/v1/receipt\n"), b...)))
}

// recoverStarted handles a crash in the middle of an operation. It never runs the
// operation again; a person has to look at the provider.
func (x *Executor) recoverStarted() {
	for d, e := range x.ledger.Undelivered() {
		if e.Receipt == "" {
			r, sig := x.sign(core.Receipt{RequestID: e.RequestID, Digest: d, State: "unknown", Detail: "The executor stopped while this was running. Check the provider before trying again"})
			if err := x.ledger.Update(d, func(n *Entry) { n.Receipt, n.Signature = r, sig }); err != nil {
				slog.Error("ledger", "err", err)
			}
		}
	}
}

func (x *Executor) deliver(ctx context.Context) {
	for d, e := range x.ledger.Undelivered() {
		if e.Receipt == "" {
			continue
		}
		if err := x.call(ctx, "POST", "/v1/executor/receipts", map[string]string{"receipt": e.Receipt, "signature": e.Signature}, nil); err != nil {
			slog.Warn("receipt not delivered yet", "request", e.RequestID, "err", err)
			continue
		}
		if err := x.ledger.Update(d, func(n *Entry) { n.Delivered = true }); err != nil {
			slog.Error("ledger", "err", err)
		}
	}
}
