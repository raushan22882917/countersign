package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"countersign/packages/core"
)

// renewal lets one agent swap its own token. Key never leaves this computer.
type renewal struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Next string `json:"next,omitempty"` // made, but not yet accepted by the server
}

// Commands typed by a person have a token of their own too.
func tokenName(agent string) string {
	if agent == "" {
		return "cli"
	}
	return agent
}

func newAgentToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return "agt_" + base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func post(base, path string, in, out any) (int, error) {
	b, _ := json.Marshal(in)
	req, err := http.NewRequest("POST", base+path, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0, errors.New("the control server could not be reached")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(raw, &e); e.Error == "" {
			e.Error = fmt.Sprintf("the control server answered %d", res.StatusCode)
		}
		return res.StatusCode, errors.New(e.Error)
	}
	return res.StatusCode, json.Unmarshal(raw, out)
}

// separate gives each named agent a token and a renewal key of its own. Both are
// made here; the server learns only a hash and a public key.
func (s *settings) separate(code string, names []string) error {
	type entry struct {
		Client    string `json:"client"`
		TokenHash string `json:"token_hash"`
		RenewKey  string `json:"renew_key"`
	}
	var ask []entry
	tokens, renews := map[string]string{}, map[string]*renewal{}
	for _, n := range names {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		tokens[n], renews[n] = newAgentToken(), &renewal{Key: base64.StdEncoding.EncodeToString(key.Seed())}
		ask = append(ask, entry{n, hashOf(tokens[n]), base64.StdEncoding.EncodeToString(pub)})
	}
	var out struct{ Agents map[string]string }
	if _, err := post(s.URL, "/v1/agent-codes/use", map[string]any{"code": code, "agents": ask}, &out); err != nil {
		return err
	}
	if s.Tokens == nil {
		s.Tokens = map[string]string{}
	}
	if s.Renew == nil {
		s.Renew = map[string]*renewal{}
	}
	for n, t := range tokens {
		if renews[n].ID = out.Agents[n]; renews[n].ID == "" {
			return errors.New("the control server did not set up every agent")
		}
		s.Tokens[n], s.Renew[n] = t, renews[n]
	}
	return nil
}

// renew replaces a token the server no longer accepts. It reports whether there is
// a different one to try. A lock keeps two programs from renewing at once.
func renew(agent, refused string) (bool, error) {
	name := tokenName(agent)
	if os.Getenv("COUNTERSIGN_TOKEN") != "" || loadSettings().Renew[name] == nil {
		return false, nil
	}
	lock, err := os.OpenFile(filepath.Join(stateDir(), "renew.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return false, err
	}
	s := loadSettings()
	r := s.Renew[name]
	if r == nil {
		return false, nil
	}
	if s.Tokens[name] != refused {
		return true, nil // another program renewed it while this one waited
	}
	seed, err := base64.StdEncoding.DecodeString(r.Key)
	if err != nil || len(seed) != ed25519.SeedSize {
		return false, errors.New("the renewal key of this agent is damaged; set it up again with a new code")
	}
	save := func() error { return writeFile(configFile(), []byte(pretty(s)), 0o600) }
	// Saved first, so a lost answer cannot lose the new token.
	if r.Next == "" {
		r.Next = newAgentToken()
		if err := save(); err != nil {
			return false, err
		}
	}
	at, h := time.Now().UnixMilli(), hashOf(r.Next)
	var out map[string]any
	if _, err := post(strings.TrimSuffix(s.URL, "/"), "/v1/agent-key/renew", map[string]any{"agent": r.ID, "token_hash": h, "at": at,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), core.RenewMessage(r.ID, h, at)))}, &out); err != nil {
		return false, err
	}
	s.Tokens[name], r.Next = r.Next, ""
	return true, save()
}
