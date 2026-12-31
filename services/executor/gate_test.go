package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type gateRig struct {
	g    *Gate
	h    Home
	mu   sync.Mutex
	sent []*http.Request
	body []string
	hold chan struct{} // if set, the provider waits for it or for the caller to go away
}

const realStripe, realOpenAI = "rk_test_realrealreal", "sk-realrealrealrealrealreal"

func hashBot(k string) string {
	h := sha256.Sum256([]byte(k))
	return hex.EncodeToString(h[:])
}

func newGateRig(t *testing.T) *gateRig {
	r := &gateRig{h: Home(t.TempDir())}
	if err := r.h.make(); err != nil {
		t.Fatal(err)
	}
	for f, k := range map[string]string{"s": realStripe, "o": realOpenAI} {
		os.WriteFile(r.h.path("keys", f), []byte(k+"\n"), 0o600)
	}
	r.g = r.open()
	return r
}

func (r *gateRig) open() *Gate {
	g := newGate(r.h)
	g.cfg = &GateCfg{Keys: map[string]string{"stripe": r.h.path("keys", "s"), "openai": r.h.path("keys", "o")}, Bots: map[string]BotCfg{
		"reader":  {System: "stripe", KeyHash: hashBot("wbot_reader"), Read: []string{"/v1/invoices"}, Calls: 1000},
		"billing": {System: "stripe", KeyHash: hashBot("wbot_billing"), Read: []string{"/v1/invoices"}, Write: []string{"/v1/invoiceitems"}, Calls: 1000, Money: 5000, Currency: "usd"},
		"writer":  {System: "openai", KeyHash: hashBot("wbot_writer"), Write: []string{"/v1/chat/completions"}, Calls: 3},
	}}
	g.heard = g.now()
	g.through = tripper(func(q *http.Request) (*http.Response, error) {
		b := ""
		if q.Body != nil {
			x, _ := io.ReadAll(q.Body)
			b = string(x)
		}
		r.mu.Lock()
		r.sent, r.body = append(r.sent, q), append(r.body, b)
		r.mu.Unlock()
		if r.hold != nil {
			select {
			case <-r.hold:
			case <-q.Context().Done():
				return nil, q.Context().Err()
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"a=b"}, "Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader("fine")), Request: q}, nil
	})
	return g
}

func (r *gateRig) do(method, uri, key, body string, head ...string) *httptest.ResponseRecorder {
	q := httptest.NewRequest(method, "http://127.0.0.1:7411/", strings.NewReader(body))
	q.URL, _ = url.Parse(uri)
	q.Host = "127.0.0.1:7411"
	if key != "" {
		q.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i < len(head); i += 2 {
		if head[i] == "Host" {
			q.Host = head[i+1]
		} else {
			q.Header.Set(head[i], head[i+1])
		}
	}
	w := httptest.NewRecorder()
	r.g.ServeHTTP(w, q)
	return w
}

func TestGateHidesTheKeyAndPassesTheCall(t *testing.T) {
	r := newGateRig(t)
	w := r.do("GET", "/stripe/v1/invoices/in_1?limit=3", "wbot_reader", "", "Stripe-Account", "acct_other", "X-HTTP-Method-Override", "DELETE", "Cookie", "a=b", "Stripe-Version", "2026-01-01")
	if w.Code != 200 || w.Body.String() != "fine" || w.Header().Get("Set-Cookie") != "" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	q := r.sent[0]
	if q.URL.String() != "https://api.stripe.com/v1/invoices/in_1?limit=3" || q.Host != "api.stripe.com" || q.Header.Get("Authorization") != "Bearer "+realStripe || q.Header.Get("Stripe-Version") == "" {
		t.Fatal(q.URL, q.Host, q.Header)
	}
	for _, k := range []string{"Stripe-Account", "X-Http-Method-Override", "Cookie", "X-Forwarded-For"} {
		if q.Header.Get(k) != "" {
			t.Error(k, "went on to the provider")
		}
	}
	// Each library puts the key somewhere else.
	basic := httptest.NewRequest("GET", "http://127.0.0.1:7411/stripe/v1/invoices", nil)
	basic.SetBasicAuth("wbot_reader", "")
	w = httptest.NewRecorder()
	r.g.ServeHTTP(w, basic)
	if w.Code != 200 || r.do("GET", "/stripe/v1/invoices", "", "", "X-Api-Key", "wbot_reader").Code != 200 {
		t.Fatal("a library's way to send the key was refused")
	}
	// Swapping the real key works from the next call, for every bot.
	os.WriteFile(r.h.path("keys", "s"), []byte("rk_test_swapped"), 0o600)
	r.do("GET", "/stripe/v1/invoices", "wbot_billing", "")
	if got := r.sent[len(r.sent)-1].Header.Get("Authorization"); got != "Bearer rk_test_swapped" {
		t.Fatal(got)
	}
	// What is kept and shown never holds a key, a query or a body.
	for _, f := range []string{"gate.json", "gate-log.jsonl"} {
		b, _ := os.ReadFile(r.h.path("data", f))
		if len(b) == 0 || strings.Contains(string(b), "rk_") || strings.Contains(string(b), "wbot_") || strings.Contains(string(b), "limit=3") {
			t.Fatal(f, string(b))
		}
	}
	if s := fmt.Sprint(r.g.bots()); strings.Contains(s, "rk_") || strings.Contains(s, hashBot("wbot_reader")) {
		t.Fatal(s)
	}
}

func TestGateRefuses(t *testing.T) {
	r := newGateRig(t)
	item := "amount=100&currency=usd&customer=cus_1"
	for name, c := range map[string][]string{
		"no key":                  {"GET", "/stripe/v1/invoices", "", ""},
		"a wrong key":             {"GET", "/stripe/v1/invoices", "wbot_x", ""},
		"the real key":            {"GET", "/stripe/v1/invoices", realStripe, ""},
		"a web page":              {"GET", "/stripe/v1/invoices", "wbot_reader", "", "Origin", "https://evil.example"},
		"a web page without cors": {"GET", "/stripe/v1/invoices", "wbot_reader", "", "Sec-Fetch-Site", "cross-site"},
		"a name that points here": {"GET", "/stripe/v1/invoices", "wbot_reader", "", "Host", "evil.example:7411"},
		"another system":          {"GET", "/openai/v1/models", "wbot_reader", ""},
		"an unknown system":       {"GET", "/evil.example/v1/invoices", "wbot_reader", ""},
		"another path":            {"GET", "/stripe/v1/customers", "wbot_reader", ""},
		"a longer name":           {"GET", "/stripe/v1/invoices_old", "wbot_reader", ""},
		"dots":                    {"GET", "/stripe/v1/invoices/../customers", "wbot_reader", ""},
		"hidden dots":             {"GET", "/stripe/v1/invoices/%2e%2e/customers", "wbot_reader", ""},
		"a hidden slash":          {"GET", "/stripe/v1/invoices%2F..%2Fcustomers", "wbot_reader", ""},
		"two slashes":             {"GET", "/stripe//v1/invoices", "wbot_reader", ""},
		"a slash at the end":      {"GET", "/stripe/v1/invoices/", "wbot_reader", ""},
		"a backslash":             {"GET", "/stripe/v1/invoices%5C..%5Ccustomers", "wbot_reader", ""},
		"a line break":            {"GET", "/stripe/v1/invoices%0d%0aX:1", "wbot_reader", ""},
		"a key in the address":    {"GET", "/stripe/v1/invoices?key=x", "wbot_reader", ""},
		"a method in the address": {"GET", "/stripe/v1/invoices?_method=DELETE", "wbot_reader", ""},
		"a change by a reader":    {"POST", "/stripe/v1/invoices", "wbot_reader", item},
		"deleting":                {"DELETE", "/stripe/v1/invoiceitems/ii_1", "wbot_billing", ""},
		"another method":          {"TRACE", "/stripe/v1/invoices", "wbot_reader", ""},
		"a refund":                {"POST", "/stripe/v1/refunds", "wbot_billing", item},
		"no amount":               {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "currency=usd"},
		"no currency":             {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=100"},
		"another currency":        {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=100&currency=eur"},
		"two amounts":             {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=1&amount=99999&currency=usd"},
		"a negative amount":       {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=-1&currency=usd"},
		"an odd amount":           {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=%2B1&currency=usd"},
		"a huge amount":           {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=99999999999999999999&currency=usd"},
		"over the limit":          {"POST", "/stripe/v1/invoiceitems", "wbot_billing", "amount=5001&currency=usd"},
		"a second kind of amount": {"POST", "/stripe/v1/invoiceitems", "wbot_billing", item + "&unit_amount=99999"},
		"a hidden amount":         {"POST", "/stripe/v1/invoiceitems", "wbot_billing", item + "&transfer_data%5Bamount%5D=9"},
		"a quantity":              {"POST", "/stripe/v1/invoiceitems", "wbot_billing", item + "&quantity=1000"},
		"a price":                 {"POST", "/stripe/v1/invoiceitems", "wbot_billing", item + "&pricing%5Bprice%5D=price_1"},
		"money to someone else":   {"POST", "/stripe/v1/invoiceitems", "wbot_billing", item + "&destination=acct_1"},
		"an amount in the query":  {"POST", "/stripe/v1/invoiceitems?amount=9999", "wbot_billing", item},
		"json":                    {"POST", "/stripe/v1/invoiceitems", "wbot_billing", `{"amount":1,"currency":"usd"}`, "Content-Type", "application/json"},
	} {
		w := r.do(c[0], c[1], c[2], c[3], c[4:]...)
		if w.Code < 400 || w.Code >= 500 || w.Header().Get("X-Worlo") != "refused" || strings.Contains(w.Body.String(), "rk_") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(r.sent) != 0 {
		t.Fatal(len(r.sent), "refused calls reached the provider")
	}
}

func TestGateLimits(t *testing.T) {
	r := newGateRig(t)
	pay := func(n int) int {
		return r.do("POST", "/stripe/v1/invoiceitems", "wbot_billing", fmt.Sprintf("amount=%d&currency=usd", n)).Code
	}
	// Fifty at once cannot pass more than the limit between them.
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { pay(300) })
	}
	wg.Wait()
	if len(r.sent) != 16 { // 16 x 300 = 4800 of 5000
		t.Fatal(len(r.sent), "payments went through")
	}
	if pay(200) != 200 || pay(1) != 403 {
		t.Fatal("the limit is not exact")
	}
	// A restart does not give a new allowance. A new day does.
	r.g = r.open()
	if pay(1) != 403 {
		t.Fatal("a restart reset the limit")
	}
	tomorrow := time.Now().Add(24 * time.Hour)
	r.g.now = func() time.Time { return tomorrow }
	r.g.contact()
	if pay(5000) != 200 {
		t.Fatal("a new day should start again")
	}
	r.g.now = time.Now
	r.g.contact()
	for i, want := range []int{200, 200, 200, 429} {
		if c := r.do("POST", "/openai/v1/chat/completions", "wbot_writer", `{}`, "Content-Type", "application/json").Code; c != want {
			t.Fatal(i, c)
		}
	}
}

func TestGateFreeze(t *testing.T) {
	r := newGateRig(t)
	get := func(k string) int { return r.do("GET", "/stripe/v1/invoices", k, "").Code }
	r.g.freeze([]string{"reader"})
	if get("wbot_reader") != 423 || get("wbot_billing") != 200 {
		t.Fatal("freezing one bot must stop only that one")
	}
	r.g.freeze([]string{"*"})
	if get("wbot_reader") != 423 || get("wbot_billing") != 423 {
		t.Fatal("an emergency stop must stop every bot")
	}
	r.g.freeze(nil)
	if get("wbot_reader") != 200 {
		t.Fatal("still frozen")
	}
	// A call that is under way is cut.
	r.hold = make(chan struct{})
	done := make(chan int)
	n := len(r.sent)
	go func() { done <- get("wbot_reader") }()
	for i := 0; ; i++ {
		r.mu.Lock()
		on := len(r.sent) > n
		r.mu.Unlock()
		if on {
			break
		}
		if time.Sleep(5 * time.Millisecond); i > 400 {
			t.Fatal("the call never started")
		}
	}
	r.g.freeze([]string{"reader"})
	select {
	case c := <-done:
		if c != 502 {
			t.Fatal(c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a running call was not cut")
	}
	r.hold = nil
	r.g.freeze(nil)
	// Without word from the server, a freeze could be missed, so the gate closes.
	r.g.heard = time.Now().Add(-11 * time.Minute)
	if get("wbot_reader") != 503 {
		t.Fatal("open without contact")
	}
	if g := newGate(r.h); !g.fresh() || g.now().Sub(g.heard) < gateContact {
		t.Fatal("a gate that just started must be closed")
	}
}

func TestGateSettings(t *testing.T) {
	ok := BotCfg{System: "stripe", KeyHash: strings.Repeat("a", 64), Read: []string{"/v1/invoices"}, Calls: 1}
	if err := (&GateCfg{Bots: map[string]BotCfg{"a": ok}}).check(); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*BotCfg){
		"unknown system":           func(b *BotCfg) { b.System = "x" },
		"no key":                   func(b *BotCfg) { b.KeyHash = "" },
		"no paths":                 func(b *BotCfg) { b.Read = nil },
		"dots":                     func(b *BotCfg) { b.Read = []string{"/v1/.."} },
		"no slash":                 func(b *BotCfg) { b.Read = []string{"v1"} },
		"no calls":                 func(b *BotCfg) { b.Calls = 0 },
		"money without a limit":    func(b *BotCfg) { b.Write = []string{"/v1/invoiceitems"} },
		"money without a currency": func(b *BotCfg) { b.Write, b.Money = []string{"/v1/invoiceitems"}, 5 },
	} {
		b := ok
		f(&b)
		if (&GateCfg{Bots: map[string]BotCfg{"a": b}}).check() == nil {
			t.Error(name, "was accepted")
		}
	}
	// It listens on this computer only, and stops when the last bot goes.
	r := newGateRig(t)
	cfg := r.g.cfg
	cfg.Port = 17411
	r.g.cfg = nil
	r.g.set(cfg)
	q, _ := http.NewRequest("GET", "http://127.0.0.1:17411/stripe/v1/invoices", nil)
	q.Header.Set("Authorization", "Bearer wbot_reader")
	res, err := http.DefaultClient.Do(q)
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	r.g.set(nil)
	if _, err := http.Get("http://127.0.0.1:17411/"); err == nil {
		t.Fatal("still listening")
	}
}
