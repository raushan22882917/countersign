package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"countersign/packages/core"
)

// The key gate lets several programs use one provider key without having it. Each
// program ("bot") has a key that only works here, on this computer. The gate
// checks what that bot may do, then adds the real key and passes the call on.
//
// It listens on this computer only. Anything that runs as the same user could
// still read the key files, so it is a wall only for bots that run as another
// user or in a container.

type GateCfg struct {
	Port int               `json:"port,omitempty"`
	Keys map[string]string `json:"keys,omitempty"` // file with the real key, by system
	Bots map[string]BotCfg `json:"bots,omitempty"`
}

type BotCfg struct {
	System   string   `json:"system"`
	KeyHash  string   `json:"key_hash"`
	Read     []string `json:"read,omitempty"`     // paths it may read
	Write    []string `json:"write,omitempty"`    // paths it may also change
	Calls    int      `json:"calls"`              // a day
	Money    int64    `json:"money,omitempty"`    // a day, in the currency's smallest unit
	Currency string   `json:"currency,omitempty"` // three letters
}

const (
	gatePort     = 7411
	gateContact  = 10 * time.Minute // without word from the server for this long, a freeze could be missed
	gateBodySize = 20 << 20
)

type gateSystem struct {
	base, header, prefix string // where the real key goes
	paste                field
	money                bool // a change can cost money, so it needs a limit
}

var gateSystems = map[string]gateSystem{
	"openai":    {"https://api.openai.com", "Authorization", "Bearer ", field{"Paste the OpenAI key", `sk-[A-Za-z0-9_-]{20,}`, "that does not look like an OpenAI key"}, false},
	"anthropic": {"https://api.anthropic.com", "X-Api-Key", "", field{"Paste the Anthropic key", `sk-ant-api[A-Za-z0-9_-]{20,}`, "use an API key, which starts with sk-ant-api"}, false},
	"gemini":    {"https://generativelanguage.googleapis.com", "X-Goog-Api-Key", "", field{"Paste the Gemini key", plainKey, notKey}, false},
	"stripe":    {"https://api.stripe.com", "Authorization", "Bearer ", field{"Paste the Stripe key", `rk_(test|live)_[A-Za-z0-9_]{10,}`, "use a restricted key, which starts with rk_. A key with full access can move all your money"}, true},
	"github":    {"https://api.github.com", "Authorization", "Bearer ", field{"Paste the GitHub key", `github_pat_[A-Za-z0-9_]{20,}`, "use a fine-grained key, which starts with github_pat_"}, false},
	"notion":    {"https://api.notion.com", "Authorization", "Bearer ", field{"Paste the Notion key", plainKey, notKey}, false},
}

func gateSystemNames() string {
	var n []string
	for s := range gateSystems {
		n = append(n, s)
	}
	slices.Sort(n)
	return strings.Join(n, ", ")
}

var (
	gatePath     = regexp.MustCompile(`^(/[A-Za-z0-9_~:@.-]+)+$`)
	currencyCode = regexp.MustCompile(`^[a-z]{3}$`)
	// Only these go on to the provider. A bot cannot act as another account or change the method.
	gateHeaders = []string{"Accept", "Content-Type", "Content-Length", "User-Agent", "Idempotency-Key", "Anthropic-Version", "Anthropic-Beta", "Openai-Beta", "Stripe-Version", "X-Github-Api-Version", "Notion-Version"}
)

func cleanPath(p string) bool {
	return gatePath.MatchString(p) && !slices.ContainsFunc(strings.Split(p, "/"), func(s string) bool { return s == "." || s == ".." })
}

// covers matches whole parts of a path, so /v1/invoices does not cover /v1/invoices_old.
func covers(list []string, p string) bool {
	return slices.ContainsFunc(list, func(a string) bool { return a == "/" || p == a || strings.HasPrefix(p, a+"/") })
}

func (g *GateCfg) check() error {
	if g == nil {
		return nil
	}
	if g.Port != 0 && (g.Port < 1024 || g.Port > 65535) {
		return errors.New("gate: the port must be from 1024 to 65535")
	}
	for n, b := range g.Bots {
		s, ok := gateSystems[b.System]
		if !match(namePattern, n) || !ok || len(b.KeyHash) != 64 || b.Calls < 1 || len(b.Read)+len(b.Write) == 0 {
			return fmt.Errorf("gate: bot %q is not valid", n)
		}
		for _, p := range append(slices.Clone(b.Read), b.Write...) {
			if p != "/" && !cleanPath(p) {
				return fmt.Errorf("gate: bot %q has a path that is not valid", n)
			}
		}
		if s.money && len(b.Write) > 0 && (b.Money < 1 || !currencyCode.MatchString(b.Currency)) {
			return fmt.Errorf("gate: bot %q can change things in %s, so it needs a daily money limit", n, b.System)
		}
	}
	return nil
}

func (b BotCfg) may() string {
	var out []string
	if len(b.Read) > 0 {
		out = append(out, "reads "+strings.Join(b.Read, ", "))
	}
	if len(b.Write) > 0 {
		out = append(out, "reads and changes "+strings.Join(b.Write, ", "))
	}
	s := fmt.Sprintf("%s; up to %d calls a day", strings.Join(out, "; "), b.Calls)
	if b.Money > 0 {
		s += fmt.Sprintf(" and %d in the smallest unit of %s", b.Money, strings.ToUpper(b.Currency))
	}
	if len(s) > 600 {
		s = s[:600]
	}
	return s
}

// use is what one bot did today. It is saved before each call goes out, so a
// restart does not give a bot a fresh allowance.
type use struct {
	Day     string `json:"day"`
	Calls   int    `json:"calls"`
	Refused int    `json:"refused"`
	Money   int64  `json:"money"`
	LastAt  string `json:"last_at,omitempty"`
}

type Gate struct {
	h       Home
	mu      sync.Mutex
	cfg     *GateCfg
	uses    map[string]*use
	frozen  []string
	heard   time.Time
	server  *http.Server
	port    int
	running map[string]map[int]context.CancelFunc // calls under way, so a freeze can cut them
	next    int
	now     func() time.Time
	through http.RoundTripper
}

func newGate(h Home) *Gate {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 5 * time.Minute
	t.Proxy = nil
	g := &Gate{h: h, uses: map[string]*use{}, running: map[string]map[int]context.CancelFunc{}, now: time.Now, through: t}
	if b, err := os.ReadFile(h.path("data", "gate.json")); err == nil {
		if json.Unmarshal(b, &g.uses) != nil || g.uses == nil {
			g.uses = map[string]*use{}
			slog.Error("the gate's daily counts were damaged and start again from zero")
		}
	}
	return g
}

// set takes over new settings and listens only while there is a bot to serve.
func (g *Gate) set(cfg *GateCfg) {
	g.mu.Lock()
	defer g.mu.Unlock()
	old := g.cfg
	g.cfg = cfg
	port := 0
	if cfg != nil && len(cfg.Bots) > 0 {
		if port = cfg.Port; port == 0 {
			port = gatePort
		}
	}
	if old != nil { // a removed bot, or one with a new key, stops at once
		for n, b := range old.Bots {
			if cfg == nil || cfg.Bots[n].KeyHash != b.KeyHash {
				g.cut(n)
			}
		}
	}
	if port == g.port {
		return
	}
	if g.server != nil {
		g.server.Close()
		g.server, g.port = nil, 0
	}
	if port == 0 {
		return
	}
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		slog.Error("the key gate cannot start; is another program using its port?", "port", port)
		return
	}
	g.port = port
	g.server = &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn)}
	go g.server.Serve(l)
}

func (g *Gate) cut(name string) {
	for _, stop := range g.running[name] {
		stop()
	}
}

// contact notes that the server answered. freeze takes over what it wants stopped.
func (g *Gate) contact() {
	g.mu.Lock()
	g.heard = g.now()
	g.mu.Unlock()
}

func (g *Gate) freeze(names []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.frozen, g.heard = names, g.now()
	for n := range g.running {
		if g.isFrozen(n) {
			g.cut(n)
		}
	}
}

func (g *Gate) fresh() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.heard.IsZero()
}

func (g *Gate) isFrozen(name string) bool {
	return slices.Contains(g.frozen, "*") || slices.Contains(g.frozen, name)
}

func (g *Gate) frozenList() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.frozen, ",")
}

// bots is all the server is told: names, limits and today's counts.
func (g *Gate) bots() []core.Bot {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []core.Bot{}
	if g.cfg == nil {
		return out
	}
	for n, b := range g.cfg.Bots {
		u := g.today(n)
		out = append(out, core.Bot{Name: n, System: b.System, May: b.may(), Calls: u.Calls, Refused: u.Refused, LastAt: u.LastAt})
	}
	slices.SortFunc(out, func(a, b core.Bot) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (g *Gate) today(name string) *use {
	day := g.now().UTC().Format(time.DateOnly)
	u := g.uses[name]
	if u == nil {
		u = &use{}
		g.uses[name] = u
	}
	if u.Day != day {
		u.Day, u.Calls, u.Refused, u.Money = day, 0, 0, 0
	}
	return u
}

// refusal is an answer the gate gives itself. The provider never sees the call.
type refusal struct {
	status int
	why    string
}

func (r refusal) Error() string { return r.why }

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, status, money := "", 0, int64(0)
	err := func() error {
		// A web page must not reach the gate, not even through a name that points here.
		host, _, e := net.SplitHostPort(r.Host)
		if e != nil {
			host = r.Host
		}
		if !slices.Contains([]string{"127.0.0.1", "localhost", "host.docker.internal"}, host) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			return refusal{403, "The key gate only answers programs on this computer."}
		}
		var b BotCfg
		var ok bool
		if name, b, ok = g.who(r); !ok {
			return refusal{401, "The key gate does not know this key."}
		}
		system, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		path = "/" + path
		if r.URL.RawPath != "" || !cleanPath(path) {
			return refusal{400, "The key gate does not accept this address."}
		}
		if system != b.System {
			return refusal{403, "This bot may only use " + b.System + "."}
		}
		q, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil || q.Has("key") || q.Has("_method") || q.Has("api_key") || q.Has("access_token") {
			return refusal{400, "The key gate does not accept a key or a method in the address."}
		}
		change := false
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			if !covers(b.Read, path) && !covers(b.Write, path) {
				return refusal{403, "This bot may not read " + path + "."}
			}
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if change = true; !covers(b.Write, path) {
				return refusal{403, "This bot may not change " + path + "."}
			}
		default:
			return refusal{403, "Nothing can be deleted through the key gate. Ask for it in Worlo, so a person approves it."}
		}
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, gateBodySize))
		if e != nil {
			return refusal{413, "This call is too large for the key gate."}
		}
		if change && gateSystems[b.System].money {
			if money, e = spend(r.Header.Get("Content-Type"), body, q, b.Currency); e != nil {
				return e
			}
		}
		key, e := g.realKey(b.System)
		if e != nil {
			return refusal{503, "The key gate has no key for " + b.System + ". Run: worlo-keys gate key " + b.System}
		}
		ctx, done, e := g.begin(r.Context(), name, b, money)
		if e != nil {
			return e
		}
		defer done()
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		status = g.pass(w, r.WithContext(ctx), gateSystems[b.System], path, key)
		return nil
	}()
	why := ""
	if err != nil {
		no := refusal{500, "The key gate could not do this."}
		errors.As(err, &no)
		status, why, money = no.status, no.why, 0
		if name != "" {
			g.mu.Lock()
			g.today(name).Refused++
			if no.status == 500 {
				slog.Error("gate", "err", err)
			}
			g.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Worlo", "refused")
		w.WriteHeader(status)
		// The shape most client libraries read an error from.
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "worlo_refused", "message": why}})
	}
	if name != "" {
		g.log(gateLine{core.Stamp(g.now()), name, r.Method, clipPath(r.URL.Path), status, money, why})
	}
}

// who finds the bot by its key, wherever the provider's own library puts one.
func (g *Gate) who(r *http.Request) (string, BotCfg, bool) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if u, _, ok := r.BasicAuth(); ok {
		key = u
	}
	for _, h := range []string{"X-Api-Key", "X-Goog-Api-Key"} {
		if key == "" {
			key = r.Header.Get(h)
		}
	}
	if !strings.HasPrefix(key, "wbot_") {
		return "", BotCfg{}, false
	}
	sum := sha256.Sum256([]byte(key))
	have := hex.EncodeToString(sum[:])
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cfg != nil {
		for n, b := range g.cfg.Bots {
			if b.KeyHash == have { // both are hashes, so timing says nothing about the key
				return n, b, true
			}
		}
	}
	return "", BotCfg{}, false
}

func (g *Gate) realKey(system string) (string, error) {
	g.mu.Lock()
	file := ""
	if g.cfg != nil {
		file = g.cfg.Keys[system]
	}
	g.mu.Unlock()
	if file == "" {
		return "", errors.New("no key")
	}
	b, err := os.ReadFile(file) // each time, so a swapped key works at once
	if k := strings.TrimSpace(string(b)); err == nil && k != "" {
		return k, nil
	}
	return "", errors.New("no key")
}

// begin takes one call, and its money, off today's allowance before anything is sent.
func (g *Gate) begin(ctx context.Context, name string, b BotCfg, money int64) (context.Context, func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.isFrozen(name) {
		return nil, nil, refusal{423, "This bot is frozen. An administrator can let it work again in the Worlo dashboard."}
	}
	if g.now().Sub(g.heard) > gateContact {
		return nil, nil, refusal{503, "This computer has not reached the Worlo server for 10 minutes, so the key gate is closed."}
	}
	if g.cfg == nil || g.cfg.Bots[name].KeyHash != b.KeyHash {
		return nil, nil, refusal{401, "The key gate does not know this key."}
	}
	u := g.today(name)
	if u.Calls >= b.Calls {
		return nil, nil, refusal{429, fmt.Sprintf("This bot has used its %d calls for today.", b.Calls)}
	}
	if money > 0 && money > b.Money-u.Money {
		return nil, nil, refusal{403, "This would go over the bot's money limit for today."}
	}
	before := *u
	u.Calls++
	u.Money += money
	u.LastAt = core.Stamp(g.now())
	raw, _ := json.Marshal(g.uses)
	if err := writeFile(g.h.path("data", "gate.json"), raw); err != nil {
		*u = before
		return nil, nil, fmt.Errorf("the daily counts could not be saved: %w", err)
	}
	ctx, stop := context.WithCancel(ctx)
	if g.running[name] == nil {
		g.running[name] = map[int]context.CancelFunc{}
	}
	g.next++
	id := g.next
	g.running[name][id] = stop
	return ctx, func() {
		stop()
		g.mu.Lock()
		delete(g.running[name], id)
		g.mu.Unlock()
	}, nil
}

// spend reads the one amount a call moves. Anything it is not sure about is refused.
func spend(kind string, body []byte, query url.Values, currency string) (int64, error) {
	no := refusal{403, "This bot has a money limit, so a change must be a form with one plain amount and one currency. Ask for anything else in Worlo."}
	if kind, _, _ = strings.Cut(kind, ";"); strings.TrimSpace(strings.ToLower(kind)) != "application/x-www-form-urlencoded" || len(query) > 0 {
		return 0, no
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return 0, no
	}
	for k := range form {
		l := strings.ToLower(k)
		if l != "amount" && l != "currency" && (strings.Contains(l, "amount") || strings.Contains(l, "price") || strings.Contains(l, "quantity") || strings.Contains(l, "currency") || strings.Contains(l, "destination")) {
			return 0, no
		}
	}
	if len(form["amount"]) != 1 || len(form["currency"]) != 1 || form.Get("currency") != currency {
		return 0, no
	}
	n, err := strconv.ParseInt(form.Get("amount"), 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != form.Get("amount") {
		return 0, no
	}
	return n, nil
}

func (g *Gate) pass(w http.ResponseWriter, r *http.Request, s gateSystem, path, key string) int {
	to, _ := url.Parse(s.base)
	status := 0
	(&httputil.ReverseProxy{
		Transport:     g.through,
		FlushInterval: -1, // answers that arrive word by word stay that way
		ErrorLog:      slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &url.URL{Scheme: to.Scheme, Host: to.Host, Path: path, RawQuery: r.URL.RawQuery}
			p.Out.Host = to.Host
			h := http.Header{}
			for _, k := range gateHeaders {
				if v := p.In.Header.Get(k); v != "" {
					h.Set(k, v)
				}
			}
			h.Set(s.header, s.prefix+key)
			p.Out.Header = h
		},
		ModifyResponse: func(res *http.Response) error {
			status = res.StatusCode
			res.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			status = 502
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			w.Write([]byte(`{"error":{"type":"worlo_unreachable","message":"The provider did not answer, or this bot was frozen meanwhile. Check there before trying again."}}` + "\n"))
		},
	}).ServeHTTP(w, r)
	return status
}

type gateLine struct {
	At     string `json:"at"`
	Bot    string `json:"bot"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	Money  int64  `json:"money,omitempty"`
	Why    string `json:"why,omitempty"`
}

func clipPath(p string) string {
	if len(p) > 300 {
		p = p[:300]
	}
	return p
}

// log keeps what each bot did on this computer. It has no query, body or answer.
func (g *Gate) log(l gateLine) {
	g.mu.Lock()
	defer g.mu.Unlock()
	path := g.h.path("data", "gate-log.jsonl")
	if i, err := os.Stat(path); err == nil && i.Size() > 10<<20 {
		os.Rename(path, path+".old")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		slog.Error("the gate's log cannot be written", "err", err)
		return
	}
	defer f.Close()
	b, _ := json.Marshal(l)
	f.Write(append(b, '\n'))
}

const gateUsage = `usage: worlo-keys gate ...
  gate                                   what is set up, and what each bot did today
  gate key SYSTEM                        save the real key, or swap it for a new one
  gate add NAME SYSTEM --read PATHS --write PATHS [--calls 1000] [--money 5000 --currency usd]
  gate renew NAME|all                    new key for one bot, or for each
  gate remove NAME
  gate log [NAME]                        what the bots did, kept on this computer
Systems: `

func splitPaths(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func (h Home) gateCommand(ctx context.Context, args []string) error {
	cfg, err := loadConfig(h.config())
	if err != nil {
		return errors.New("this computer has not joined yet. Create a code in the dashboard, under Connect")
	}
	g := cfg.Gate
	if g == nil {
		g = &GateCfg{}
	}
	usage := errors.New(gateUsage + gateSystemNames())
	change := func(f func(*GateCfg) error) error {
		if err := h.edit(ctx, func(c *Config) error {
			if c.Gate == nil {
				c.Gate = &GateCfg{}
			}
			if c.Gate.Keys == nil {
				c.Gate.Keys = map[string]string{}
			}
			if c.Gate.Bots == nil {
				c.Gate.Bots = map[string]BotCfg{}
			}
			if err := f(c.Gate); err != nil {
				return err
			}
			return c.Gate.check()
		}); err != nil {
			return fmt.Errorf("%w. Nothing was changed", err)
		}
		if err := h.wait(ctx); err != nil {
			return fmt.Errorf("it is saved, but it does not work yet: %w", err)
		}
		return nil
	}
	port := g.Port
	if port == 0 {
		port = gatePort
	}
	give := func(name, system, key string) {
		fmt.Printf("\n%s\n  Address: http://127.0.0.1:%d/%s\n  Key:     %s\n", name, port, system, key)
	}
	fresh := func() (string, string) {
		key := "wbot_" + rand.Text() + rand.Text()
		sum := sha256.Sum256([]byte(key))
		return key, hex.EncodeToString(sum[:])
	}
	what := ""
	if len(args) > 0 {
		what, args = args[0], args[1:]
	}
	switch {
	case what == "" && len(args) == 0:
		if len(g.Bots) == 0 {
			fmt.Println("No bot uses the key gate yet.\n" + usage.Error())
			return nil
		}
		view := newGate(h)
		view.cfg = g
		for _, b := range view.bots() {
			fmt.Printf("%s (%s)\n  %s\n  today: %d calls, %d refused\n", b.Name, b.System, b.May, b.Calls, b.Refused)
		}
		return nil
	case what == "key" && len(args) == 1:
		s, ok := gateSystems[args[0]]
		if !ok {
			return usage
		}
		key, err := askAll(s.paste)
		if err != nil {
			return fmt.Errorf("%w. Nothing was changed", err)
		}
		if strings.HasPrefix(key[0], "sk-admin-") {
			return errors.New("that is an admin key, which can change your whole account. Use an ordinary key. Nothing was changed")
		}
		file := h.path("keys", "gate-"+args[0]+".key")
		_, old := os.Stat(file)
		if err := writeFile(file, []byte(key[0]+"\n")); err != nil {
			return err
		}
		if err := change(func(g *GateCfg) error { g.Keys[args[0]] = file; return nil }); err != nil {
			return err
		}
		fmt.Printf("Saved on this computer. Every bot that uses %s has the new key from its next call.\n", args[0])
		if old == nil {
			fmt.Println("Now delete the old key at the provider. Until then, a copy of it still works.")
		}
		return nil
	case what == "add" && len(args) >= 2:
		f := flag.NewFlagSet("add", flag.ContinueOnError)
		read, write := f.String("read", "", "paths it may read, with commas"), f.String("write", "", "paths it may also change")
		calls, money, currency := f.Int("calls", 1000, "calls a day"), f.Int64("money", 0, "money a day, in the smallest unit, such as cents"), f.String("currency", "", "three letters, such as usd")
		if err := f.Parse(args[2:]); err != nil || f.NArg() > 0 {
			return usage
		}
		name, system := args[0], args[1]
		if _, ok := gateSystems[system]; !ok || !match(namePattern, name) {
			return usage
		}
		key, sum := fresh()
		b := BotCfg{System: system, KeyHash: sum, Read: splitPaths(*read), Write: splitPaths(*write), Calls: *calls, Money: *money, Currency: strings.ToLower(*currency)}
		if len(b.Read)+len(b.Write) == 0 {
			return errors.New("say what it may use, such as --read /v1/invoices. Use / for everything")
		}
		if err := change(func(g *GateCfg) error {
			if g.Keys[system] == "" {
				return fmt.Errorf("save the real key first: worlo-keys gate key %s", system)
			}
			if _, ok := g.Bots[name]; ok {
				return fmt.Errorf("there is already a bot called %s", name)
			}
			g.Bots[name] = b
			return nil
		}); err != nil {
			return err
		}
		fmt.Println("Done. Put these in the bot's settings, in place of the provider's address and key.\nThe key is not shown again.")
		give(name, system, key)
		return nil
	case what == "renew" && len(args) == 1:
		type pair struct{ name, system, key string }
		var made []pair
		if err := change(func(g *GateCfg) error {
			for n, b := range g.Bots {
				if args[0] == "all" || args[0] == n {
					var key string
					key, b.KeyHash = fresh()
					g.Bots[n] = b
					made = append(made, pair{n, b.System, key})
				}
			}
			if len(made) == 0 {
				return errors.New("there is no such bot")
			}
			return nil
		}); err != nil {
			return err
		}
		slices.SortFunc(made, func(a, b pair) int { return strings.Compare(a.name, b.name) })
		fmt.Println("Done. The old bot keys no longer work. Put the new ones in each bot's settings.")
		for _, m := range made {
			give(m.name, m.system, m.key)
		}
		return nil
	case what == "remove" && len(args) == 1:
		if err := change(func(g *GateCfg) error {
			if _, ok := g.Bots[args[0]]; !ok {
				return errors.New("there is no such bot")
			}
			delete(g.Bots, args[0])
			return nil
		}); err != nil {
			return err
		}
		fmt.Println("Done. Its key no longer works.")
		return nil
	case what == "log" && len(args) <= 1:
		f, err := os.Open(h.path("data", "gate-log.jsonl"))
		if err != nil {
			fmt.Println("Nothing has used the key gate yet.")
			return nil
		}
		defer f.Close()
		var last []string
		for s := bufio.NewScanner(f); s.Scan(); {
			var l gateLine
			if json.Unmarshal(s.Bytes(), &l) != nil || len(args) == 1 && l.Bot != args[0] {
				continue
			}
			last = append(last, strings.TrimSpace(fmt.Sprintf("%s  %-16s %-6s %s  %d  %s", l.At, l.Bot, l.Method, l.Path, l.Status, l.Why)))
			if len(last) > 100 {
				last = last[1:]
			}
		}
		fmt.Println(strings.Join(last, "\n"))
		return nil
	}
	return usage
}
