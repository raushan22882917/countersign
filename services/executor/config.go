package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

// Config is written by the customer. It is the local authority: the control
// server cannot change any of it.
type Config struct {
	ControlURL string                `json:"control_url"`
	Org        string                `json:"org"` // pinned; an envelope for another organisation is refused
	Approver   core.Site             `json:"approver"`
	Rules      map[string]core.Rule  `json:"rules"` // by operation type; an operation without a rule never runs
	Accounts   map[string]AccountCfg `json:"accounts"`
	SlackFile  string                `json:"slack_file,omitempty"` // holds a Slack webhook address
	Health     bool                  `json:"health,omitempty"`     // tell the dashboard if this computer is protected
	Gate       *GateCfg              `json:"gate,omitempty"`       // lets bots use a key without having it
}

type AccountCfg struct {
	Provider        string   `json:"provider"`
	TokenFile       string   `json:"token_file,omitempty"`       // every provider with a key except AWS
	Scope           string   `json:"scope,omitempty"`            // the one zone, project or subscription this account may touch
	Repositories    []string `json:"repositories,omitempty"`     // GitHub, as owner/name
	AccountID       string   `json:"account_id,omitempty"`       // AWS, 12 digits
	CredentialsFile string   `json:"credentials_file,omitempty"` // AWS, one line ID:SECRET; leave out to use the machine identity
}

func loadConfig(path string) (Config, error) {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if !strings.HasPrefix(c.Approver.Origin, "https://") && !strings.HasPrefix(c.Approver.Origin, "http://localhost") {
		return c, errors.New("approver.origin must use https")
	}
	for t, r := range c.Rules {
		if _, ok := catalog.All[t]; !ok {
			return c, fmt.Errorf("rules: unknown operation %q", t)
		}
		if r.MinApprovals < 1 || len(r.Groups) == 0 {
			return c, fmt.Errorf("rules: %s needs min_approvals of at least 1 and a group", t)
		}
	}
	if err := c.Gate.check(); err != nil {
		return c, err
	}
	// The copy on Worlo's own server only practises. Keys belong on the user's
	// computer, so here an account with a key stops the program from starting.
	if os.Getenv("PRACTICE_ONLY") != "" {
		for name, a := range c.Accounts {
			if a.Provider != "sandbox" || a.TokenFile != "" || a.CredentialsFile != "" {
				return c, fmt.Errorf("%s is refused: this server never holds keys. Connect it from your own computer", name)
			}
		}
		if c.Gate != nil {
			return c, errors.New("a key gate is refused: this server never holds keys")
		}
		if c.SlackFile != "" {
			return c, errors.New("a Slack address is refused: this server never holds keys")
		}
	}
	return c, nil
}

func loadKey(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, "executor.key")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		return k, writeFile(path, []byte(base64.StdEncoding.EncodeToString(k.Seed())))
	}
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("executor.key is damaged")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// writeFile replaces a file so that a crash leaves either the old or new version.
func writeFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func loadTrust(dir string) ([]core.TrustedKey, error) {
	var t []core.TrustedKey
	b, err := os.ReadFile(filepath.Join(dir, "trust.json"))
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	return t, json.Unmarshal(b, &t)
}

func saveTrust(dir string, t []core.TrustedKey) error {
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "trust.json"), b)
}

func trustHash(t []core.TrustedKey) string {
	s := make([]string, len(t))
	for i, k := range t {
		g := slices.Clone(k.Groups)
		slices.Sort(g)
		s[i] = core.KeyFingerprint(k.Person, k.CredentialID, k.PublicKey) + strings.Join(g, ",")
	}
	slices.Sort(s)
	h := sha256.Sum256([]byte(strings.Join(s, "\n")))
	return hex.EncodeToString(h[:])
}

// Ledger remembers every operation that was started, on disk, before it starts.
// It is what makes "one use" true even if the control server is hostile.
type Ledger struct {
	mu   sync.Mutex
	path string
	m    map[string]*Entry
}

type Entry struct {
	RequestID string `json:"request_id"`
	Receipt   string `json:"receipt,omitempty"`
	Signature string `json:"signature,omitempty"`
	Delivered bool   `json:"delivered,omitempty"`
}

func openLedger(dir string) (*Ledger, error) {
	l := &Ledger{path: filepath.Join(dir, "ledger.json"), m: map[string]*Entry{}}
	b, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	return l, json.Unmarshal(b, &l.m)
}

func (l *Ledger) save() error {
	b, err := json.Marshal(l.m)
	if err != nil {
		return err
	}
	return writeFile(l.path, b)
}

func (l *Ledger) Used(digest string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[digest] != nil
}

func (l *Ledger) Start(digest, request string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[digest] != nil {
		return errors.New("this approval was already used")
	}
	l.m[digest] = &Entry{RequestID: request}
	if err := l.save(); err != nil {
		delete(l.m, digest)
		return err
	}
	return nil
}

func (l *Ledger) Update(digest string, f func(*Entry)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.m[digest]; e != nil {
		f(e)
	}
	return l.save()
}

func (l *Ledger) Undelivered() map[string]Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]Entry{}
	for d, e := range l.m {
		if !e.Delivered {
			out[d] = *e
		}
	}
	return out
}
