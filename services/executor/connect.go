package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/term"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

const connectUsage = `usage: worlo-keys connect ...
  github OWNER/REPO                    one repository, with a fine-grained key
  aws ACCOUNT_ID                       one AWS account, with an access key
  digitalocean|vercel|railway|render|heroku|terraform NAME
  slackworkspace|notion|hubspot|razorpay|xero|canva|openai|anthropic NAME
  stripe|postgres|mysql|mongodb NAME
  supabase NAME PROJECT_ID             cloudflare NAME ZONE_ID
  gitlab NAME PROJECT_ID               netlify NAME SITE_ID
  salesforce NAME ACME.my.salesforce.com
  okta NAME ACME.okta.com              bamboohr COMPANY
  paypal NAME sandbox|live             quickbooks COMPANY sandbox|live
  zohobooks ORGANISATION com|eu|in|com.au|jp
  dockerhub ORGANISATION               entra TENANT APP
  azure SUBSCRIPTION TENANT APP
  googlecloud|firebase PROJECT < KEYFILE.json
  googleworkspace NAME ADMIN_EMAIL < KEYFILE.json
  kubernetes NAME < KEY.json
  slack                                a message for each new request`

// Tests point these at a stand-in.
var githubBase, slackHooks = "https://api.github.com", "https://hooks.slack.com"

var typed = bufio.NewReader(os.Stdin)

// ask reads one line. Keys stay hidden, and spaces picked up while copying are dropped.
func ask(label string, hidden bool) (string, error) {
	if hidden {
		label += " (it stays hidden)"
	}
	fmt.Fprint(os.Stderr, label+": ")
	var s string
	if fd := int(os.Stdin.Fd()); hidden && term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", errors.New("nothing was read")
		}
		s = string(b)
	} else {
		s, _ = typed.ReadString('\n')
	}
	return strings.Join(strings.Fields(s), ""), nil
}

// field is one thing to paste, with the shape it must have.
type field struct{ label, shape, bad string }

func askAll(fs ...field) ([]string, error) {
	var out []string
	for _, f := range fs {
		v, err := ask(f.label, true)
		if err != nil {
			return nil, err
		}
		if !match(f.shape, v) {
			return nil, errors.New(f.bad)
		}
		out = append(out, v)
	}
	return out, nil
}

func match(shape, v string) bool { return regexp.MustCompile(`^(?:` + shape + `)$`).MatchString(v) }

const (
	namePattern = `[a-z0-9][a-z0-9-]{0,39}`
	uuidPattern = `[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`
	mailPattern = `[a-z0-9._+-]{1,64}@[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63}){1,5}`
)

// recipe is how to connect a provider: what follows its name on the command
// line, and what to paste. The pasted parts are saved joined by ":".
type recipe struct {
	args  []string
	paste []field
	scope func(a []string) string
	key   func(h Home, c Config, a []string) (string, error) // instead of paste
	pre   func(a []string) string                            // goes before what was pasted
}

func simple(label, shape, bad string, more ...string) recipe {
	r := recipe{args: append([]string{namePattern}, more...), paste: []field{{label, shape, bad}}}
	if len(more) > 0 {
		r.scope = second
	}
	return r
}

func first(a []string) string  { return a[0] }
func second(a []string) string { return a[1] }

var appKeys = []field{{"Paste the Client ID", `[A-Za-z0-9._-]{8,200}`, "that does not look like a client ID"}, {"Paste the Client Secret", `[A-Za-z0-9._-]{8,200}`, "that does not look like a client secret"}}

const plainKey, notKey = `[A-Za-z0-9_.-]{20,}`, "that does not look like a key"

var recipes = map[string]recipe{
	"github":          {args: []string{`[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}`}, key: githubKey},
	"aws":             {args: []string{`[0-9]{12}`}, paste: []field{{"Paste the access key ID", `AKIA[A-Z0-9]{12,28}`, "that is not an access key ID for a user, which starts with AKIA"}, {"Paste the secret access key", `[A-Za-z0-9/+=]{30,80}`, "that is not a secret access key"}}},
	"digitalocean":    simple("Paste the DigitalOcean key", plainKey, notKey),
	"vercel":          simple("Paste the Vercel key", plainKey, notKey),
	"railway":         simple("Paste the Railway key", plainKey, notKey),
	"render":          simple("Paste the Render key", plainKey, notKey),
	"heroku":          simple("Paste the Heroku key", plainKey, notKey),
	"terraform":       simple("Paste the Terraform key", plainKey, notKey),
	"notion":          simple("Paste the Notion key", plainKey, notKey),
	"hubspot":         simple("Paste the HubSpot key", plainKey, notKey),
	"supabase":        simple("Paste the Supabase key", plainKey, notKey, `[a-z]{20}`),
	"cloudflare":      simple("Paste the Cloudflare key", plainKey, notKey, `[0-9a-f]{32}`),
	"gitlab":          simple("Paste the GitLab key", plainKey, notKey, `[1-9][0-9]{0,14}`),
	"netlify":         simple("Paste the Netlify key", plainKey, notKey, uuidPattern),
	"okta":            simple("Paste the Okta key", plainKey, notKey, `[a-z0-9][a-z0-9-]{0,62}\.(okta|okta-emea|oktapreview|okta-gov)\.com`),
	"slackworkspace":  simple("Paste the bot token", `xoxb-[A-Za-z0-9_.-]{15,}`, "use the app's bot token, which starts with xoxb-"),
	"openai":          simple("Paste the OpenAI admin key", `sk-admin-[A-Za-z0-9_.-]{11,}`, "use an admin key, which starts with sk-admin-"),
	"anthropic":       simple("Paste the Anthropic admin key", `sk-ant-(admin|api)01-[A-Za-z0-9_.-]{7,}`, "use an admin key, which starts with sk-ant-admin01- or sk-ant-api01-"),
	"stripe":          simple("Paste the Stripe key", `rk_(test|live)_[A-Za-z0-9_]{10,}`, "use a restricted key, which starts with rk_. A key with full access can move all your money"),
	"postgres":        simple("Paste the database address", `(postgres|postgresql)://[^@]+@.+/.+`, "that is not a PostgreSQL address"),
	"mysql":           simple("Paste the database address", `mysql://[^@]+@.+/.+`, "that is not a MySQL address"),
	"mongodb":         simple("Paste the database address", `(mongodb|mongodb\+srv)://[^@]+@.+/.+`, "that is not a MongoDB address"),
	"bamboohr":        {args: []string{namePattern}, scope: first, paste: []field{{"Paste the BambooHR key", plainKey, notKey}}},
	"dockerhub":       {args: []string{`[a-z0-9][a-z0-9_-]{1,38}`}, scope: first, paste: []field{{"Paste the access token", `dckr_(oat|pat)_[A-Za-z0-9_-]{10,}`, "use an access token, which starts with dckr_oat_ or dckr_pat_, not your password"}}},
	"razorpay":        {args: []string{namePattern}, paste: []field{{"Paste the Key ID", `rzp_(test|live)_[A-Za-z0-9]+`, "a Razorpay Key ID starts with rzp_test_ or rzp_live_"}, {"Paste the Key Secret", `[A-Za-z0-9_-]{16,200}`, "that does not look like a secret"}}},
	"paypal":          {args: []string{namePattern, `sandbox|live`}, scope: second, paste: []field{{"Paste the Client ID", `[A-Za-z0-9_-]{20,200}`, "that does not look like a client ID"}, {"Paste the secret", `[A-Za-z0-9_-]{16,200}`, "that does not look like a secret"}}},
	"salesforce":      {args: []string{namePattern, `[a-z0-9][a-z0-9-]{0,62}(\.[a-z]{2,20})?\.my\.salesforce\.com`}, scope: second, paste: []field{{"Paste the consumer key", `[A-Za-z0-9._]{20,250}`, "that does not look like a consumer key"}, {"Paste the consumer secret", `[A-Za-z0-9]{16,200}`, "that does not look like a consumer secret"}}},
	"xero":            {args: []string{namePattern}, paste: appKeys},
	"entra":           {args: []string{uuidPattern, uuidPattern}, paste: []field{clientSecret}, pre: func(a []string) string { return a[0] + ":" + a[1] + ":" }},
	"azure":           {args: []string{uuidPattern, uuidPattern, uuidPattern}, scope: first, paste: []field{clientSecret}, pre: func(a []string) string { return a[1] + ":" + a[2] + ":" }},
	"googlecloud":     {args: []string{`[a-z][a-z0-9-]{4,28}[a-z0-9]`}, scope: first, key: serviceKey},
	"firebase":        {args: []string{`[a-z][a-z0-9-]{4,28}[a-z0-9]`}, scope: first, key: serviceKey},
	"googleworkspace": {args: []string{namePattern, mailPattern}, scope: second, key: serviceKey},
	"kubernetes":      {args: []string{namePattern}, key: clusterKey},
	"zohobooks":       {args: []string{`[0-9]{5,20}`, `com|eu|in|com\.au|jp`}, scope: func(a []string) string { return a[1] + ":" + a[0] }, key: zohoKey},
	"quickbooks":      {args: []string{`[0-9]{5,25}`, `sandbox|live`}, scope: func(a []string) string { return a[1] + ":" + a[0] }, key: quickBooksKey},
	"canva":           {args: []string{namePattern}, key: canvaKey},
}

var clientSecret = field{"Paste the client secret (the password)", `[A-Za-z0-9~._-]{20,}`, "that does not look like a client secret"}

func (h Home) connect(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(connectUsage)
	}
	cfg, err := loadConfig(h.config())
	if err != nil {
		return errors.New("this computer has not joined yet. Create a code in the dashboard, under Connect")
	}
	provider, args := args[0], args[1:]
	if provider == "slack" && len(args) == 0 {
		return h.connectSlack(ctx)
	}
	r, ok := recipes[provider]
	if !ok || len(args) != len(r.args) {
		return errors.New(connectUsage)
	}
	for i, shape := range r.args {
		if !match(shape, args[i]) {
			return fmt.Errorf("%q is not valid here\n%s", args[i], connectUsage)
		}
	}
	var key string
	if r.key != nil {
		key, err = r.key(h, cfg, args)
	} else {
		var parts []string
		if parts, err = askAll(r.paste...); err == nil {
			key = strings.Join(parts, ":")
			if r.pre != nil {
				key = r.pre(args) + key
			}
		}
	}
	if err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	account, a := provider+":"+args[0], AccountCfg{Provider: provider}
	if r.scope != nil {
		a.Scope = r.scope(args)
	}
	switch provider {
	case "github":
		a.Repositories = []string{args[0]}
	case "aws":
		a.AccountID = args[0]
	}
	// A GitHub owner cannot contain "_", so two repositories never share a file.
	file := h.path("keys", provider+"-"+strings.ReplaceAll(strings.ToLower(args[0]), "/", "__")+".key")
	if err := h.try(ctx, a, file, key); err != nil {
		return fmt.Errorf("not connected: %w. Nothing was changed", err)
	}
	place(&a, file)
	before, _ := os.ReadFile(file)
	err = h.edit(ctx, func(c *Config) error {
		if err := writeFile(file, []byte(key+"\n")); err != nil {
			return err
		}
		if c.Accounts == nil {
			c.Accounts = map[string]AccountCfg{}
		}
		if c.Rules == nil {
			c.Rules = map[string]core.Rule{}
		}
		c.Accounts[account] = a
		for t, rule := range startRules(provider) {
			if _, ok := c.Rules[t]; !ok { // rules you already changed are kept
				c.Rules[t] = rule
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if old := strings.TrimSpace(string(before)); old != "" && old != key {
		forgetSignIn(h.data(), old)
	}
	return h.finish(ctx, "Connected "+account+". Its key is only on this computer.")
}

func place(a *AccountCfg, file string) {
	if a.Provider == "aws" {
		a.CredentialsFile = file
	} else {
		a.TokenFile = file
	}
}

// try tests a key before anything is saved. The real file is not touched.
func (h Home) try(ctx context.Context, a AccountCfg, file, key string) error {
	test := file + ".new"
	if err := writeFile(test, []byte(key+"\n")); err != nil {
		return err
	}
	defer os.Remove(test)
	place(&a, test)
	p, err := openProvider(a, h.data())
	if err != nil {
		return err
	}
	if c, ok := p.(interface{ Check(context.Context) error }); ok {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := c.Check(ctx); err != nil {
			if old, _ := os.ReadFile(file); strings.TrimSpace(string(old)) != key {
				forgetSignIn(h.data(), key)
			}
			return err
		}
	}
	return nil
}

func (h Home) finish(ctx context.Context, done string) error {
	fmt.Println(done)
	if err := h.wait(ctx); err != nil {
		return fmt.Errorf("it is saved, but not in use yet: %w. Start Worlo with: %s install", err, short(h.bin()))
	}
	fmt.Println("The dashboard shows the change now.")
	return nil
}

func (h Home) remove(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: worlo-keys remove NAME, with a name from: worlo-keys list")
	}
	name, file := args[0], ""
	err := h.edit(ctx, func(c *Config) error {
		if name == "slack" && c.SlackFile != "" {
			file, c.SlackFile = c.SlackFile, ""
			return nil
		}
		a, ok := c.Accounts[name]
		if !ok {
			return fmt.Errorf("nothing called %q is connected", name)
		}
		delete(c.Accounts, name)
		file = a.TokenFile + a.CredentialsFile
		for _, b := range c.Accounts {
			if b.TokenFile+b.CredentialsFile == file {
				file = "" // another connection still uses this key
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Only files this program made are deleted.
	if file != "" && filepath.Dir(file) == h.path("keys") {
		if b, err := os.ReadFile(file); err == nil {
			forgetSignIn(h.data(), strings.TrimSpace(string(b)))
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return h.finish(ctx, "Removed "+name+" and deleted its key from this computer. Delete the key at the provider too.")
}

func get(ctx context.Context, address string, head map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range head {
		req.Header.Set(k, v)
	}
	res, err := quick.Do(req)
	if err == nil {
		res.Body.Close()
	}
	return res, err
}

var quick = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func githubKey(_ Home, _ Config, a []string) (string, error) {
	v, err := askAll(field{"Paste the GitHub key for " + a[0], `github_pat_[A-Za-z0-9_]+`, "use a fine-grained key, which starts with github_pat_. Classic keys reach every repository you have"})
	if err != nil {
		return "", err
	}
	ctx, head := context.Background(), map[string]string{"Authorization": "Bearer " + v[0], "Accept": "application/vnd.github+json"}
	res, err := get(ctx, githubBase+"/repos/"+a[0], head)
	if err != nil {
		return "", errors.New("GitHub could not be reached")
	}
	if res.StatusCode != 200 {
		return "", fmt.Errorf("GitHub answered %d for %s. Check the key's repository access", res.StatusCode, a[0])
	}
	expires := res.Header.Get("Github-Authentication-Token-Expiration")
	if expires == "" {
		return "", errors.New("this key never expires. Create one with an expiry date")
	}
	// Only a key with the Administration permission can read this.
	if res, err = get(ctx, githubBase+"/repos/"+a[0]+"/invitations", head); err != nil {
		return "", errors.New("GitHub could not be reached")
	}
	if res.StatusCode != 200 {
		return "", fmt.Errorf("the key lacks the Administration permission (GitHub answered %d)", res.StatusCode)
	}
	fmt.Println("The key expires " + expires + ".")
	return v[0], nil
}

func piped(limit int64, v any) error {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("send the key file to this command, as the guide shows")
	}
	return json.NewDecoder(io.LimitReader(typed, limit)).Decode(v)
}

func serviceKey(Home, Config, []string) (string, error) {
	var k struct {
		Type  string `json:"type"`
		ID    string `json:"private_key_id"`
		Key   string `json:"private_key"`
		Email string `json:"client_email"`
	}
	if err := piped(20000, &k); err != nil || k.Type != "service_account" || k.Key == "" || k.Email == "" {
		return "", errors.New("that is not a service account key file")
	}
	b, err := json.Marshal(k)
	return string(b), err
}

func clusterKey(Home, Config, []string) (string, error) {
	var k struct {
		Server string `json:"server"`
		CA     string `json:"ca"`
		Token  string `json:"token"`
	}
	if err := piped(50000, &k); err != nil || !strings.HasPrefix(k.Server, "https://") || k.CA == "" || k.Token == "" {
		return "", errors.New("that is not a cluster key. Its address must start with https://")
	}
	b, err := json.Marshal(k)
	return string(b), err
}

// swap trades a one-time code for a lasting key.
func swap(name, address string, form url.Values, user, secret string) (string, error) {
	req, err := http.NewRequest(http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if user != "" {
		req.Header.Set("Authorization", basicAuth(user, secret))
	}
	t, err := askToken(quick, name, req)
	if err != nil {
		return "", fmt.Errorf("%w. Codes work once and only for a few minutes", err)
	}
	if !match(`[A-Za-z0-9._~+/=-]{8,}`, t.Refresh) {
		return "", errors.New("the sign-in gave no lasting key")
	}
	return t.Refresh, nil
}

func zohoKey(_ Home, _ Config, a []string) (string, error) {
	v, err := askAll(append(appKeys[:2:2], field{"Paste the generated code", `[A-Za-z0-9._-]{10,}`, "that does not look like a code"})...)
	if err != nil {
		return "", err
	}
	lasting, err := swap("Zoho", "https://accounts.zoho."+a[1]+"/oauth/v2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {v[0]}, "client_secret": {v[1]}, "code": {v[2]}}, "", "")
	return v[0] + ":" + v[1] + ":" + lasting, err
}

// consent has the user agree in their browser and paste where they landed. The
// code in that address is useless without the secret, which never leaves here.
func consent(address, state string) (url.Values, error) {
	fmt.Printf("\nOpen this address in your browser and agree:\n\n%s\n\nYou land on your Worlo page. Copy the whole address from the address bar.\n", address)
	s, err := ask("Paste that address", true)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(s)
	if err != nil || u.Query().Get("state") != state {
		return nil, errors.New("that address is not from this sign-in")
	}
	if u.Query().Get("code") == "" {
		return nil, errors.New("that address holds no code. Did you agree")
	}
	return u.Query(), nil
}

func quickBooksKey(_ Home, c Config, a []string) (string, error) {
	v, err := askAll(appKeys...)
	if err != nil {
		return "", err
	}
	back, state := c.ControlURL+"/connect/", rand.Text()
	q, err := consent("https://appcenter.intuit.com/connect/oauth2?"+url.Values{"response_type": {"code"}, "client_id": {v[0]}, "state": {state}, "redirect_uri": {back}, "scope": {"com.intuit.quickbooks.accounting"}}.Encode(), state)
	if err != nil {
		return "", err
	}
	if q.Get("realmId") != a[0] {
		return "", errors.New("you agreed for another company than " + a[0])
	}
	lasting, err := swap("QuickBooks", "https://oauth.platform.intuit.com/oauth2/v1/tokens/bearer", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {back}}, v[0], v[1])
	return v[0] + ":" + v[1] + ":" + lasting, err
}

func canvaKey(_ Home, c Config, _ []string) (string, error) {
	v, err := askAll(appKeys...)
	if err != nil {
		return "", err
	}
	back, state, verifier := c.ControlURL+"/connect/", rand.Text(), rand.Text()+rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	// Canva wants spaces in the scope written as %20, not as "+".
	q, err := consent("https://www.canva.com/api/oauth/authorize?"+strings.ReplaceAll(url.Values{"response_type": {"code"}, "client_id": {v[0]}, "state": {state}, "redirect_uri": {back}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "scope": {"design:meta:read design:content:write folder:read folder:write"}}.Encode(), "+", "%20"), state)
	if err != nil {
		return "", err
	}
	lasting, err := swap("Canva", "https://api.canva.com/rest/v1/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {back}, "code_verifier": {verifier}}, v[0], v[1])
	return v[0] + ":" + v[1] + ":" + lasting, err
}

func (h Home) connectSlack(ctx context.Context) error {
	v, err := askAll(field{"Paste the Slack webhook address", `https://hooks\.slack\.com/services/[A-Za-z0-9/]+`, "that is not a Slack webhook address"})
	if err == nil {
		err = postSlack(ctx, v[0], "Worlo is connected. New requests will appear here.")
	}
	if err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	file := h.path("keys", "slack.key")
	if err := h.edit(ctx, func(c *Config) error { c.SlackFile = file; return writeFile(file, []byte(v[0]+"\n")) }); err != nil {
		return err
	}
	return h.finish(ctx, "Connected Slack. A test message is in your channel.")
}

func postSlack(ctx context.Context, address, text string) error {
	b, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.Replace(address, "https://hooks.slack.com", slackHooks, 1), bytes.NewReader(b))
	if err != nil {
		return errors.New("the Slack address is not valid") // the reason would show the address
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := quick.Do(req)
	if err != nil {
		return errors.New("Slack could not be reached")
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("Slack answered %d", res.StatusCode)
	}
	return nil
}

// tellSlack says that a request waits for approval. It holds nothing the requester wrote.
func (x *Executor) tellSlack(ctx context.Context, w Work) {
	if x.cfg.SlackFile == "" {
		return
	}
	b, err := os.ReadFile(x.cfg.SlackFile)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err = postSlack(ctx, strings.TrimSpace(string(b)), fmt.Sprintf("Approval needed: %s in %s\n%s/#%s", catalog.All[w.Type].Title, w.Account, x.cfg.Approver.Origin, w.RequestID))
	}
	if err != nil {
		slog.Warn("Slack was not told", "request", w.RequestID)
	}
}
