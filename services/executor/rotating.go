package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type savedSignIn struct {
	Token   string    `json:"token"`
	Until   time.Time `json:"until"`
	Refresh string    `json:"refresh"`
}

// rotating signs in where every sign-in replaces the key: QuickBooks and Canva.
// The newest key is saved in the executor's own data before it is used. The file
// is named after the key it grew from, so going back to an old key still works.
// A lock keeps a test and the running executor from using the same key twice.
func rotating(h *http.Client, dir, name, address string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, key string) (string, error) {
		m := oauthKey.FindStringSubmatch(key)
		if m == nil {
			return "", fmt.Errorf("the %s key file is damaged", name)
		}
		bad := fmt.Errorf("the %s sign-in cannot be saved", name)
		folder := filepath.Join(dir, "signins")
		if os.MkdirAll(folder, 0o700) != nil {
			return "", bad
		}
		sum := sha256.Sum256([]byte(key))
		path := filepath.Join(folder, hex.EncodeToString(sum[:])+".json")
		lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return "", bad
		}
		defer lock.Close() // also gives the lock back
		if err := takeLock(ctx, lock); err != nil {
			return "", fmt.Errorf("the %s sign-in is busy", name)
		}
		s := savedSignIn{Refresh: m[3]}
		if b, err := os.ReadFile(path); err == nil {
			if json.Unmarshal(b, &s) != nil || s.Refresh == "" {
				return "", fmt.Errorf("the saved %s sign-in is damaged. Connect it again", name)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", bad
		}
		if s.Token != "" && time.Now().Before(s.Until) {
			return s.Token, nil
		}
		// Make sure the new key can be saved before the old one is spent.
		next, err := os.CreateTemp(folder, "next-")
		if err != nil {
			return "", bad
		}
		defer os.Remove(next.Name())
		defer next.Close()
		// Once sent, this must not be cut short: the answer holds the only new key.
		req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodPost, address,
			strings.NewReader(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.Refresh}}.Encode()))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", basicAuth(m[1], m[2]))
		t, err := askToken(h, name, req)
		if err != nil {
			return "", err
		}
		if t.Refresh != "" {
			s.Refresh = t.Refresh
		}
		s.Token, s.Until = t.Token, time.Now().Add(time.Duration(t.Expires)*time.Second-2*time.Minute)
		b, _ := json.Marshal(s)
		if _, err := next.Write(b); err != nil || next.Sync() != nil || os.Rename(next.Name(), path) != nil {
			return "", fmt.Errorf("the new %s sign-in could not be saved. Connect it again", name)
		}
		return s.Token, nil
	}
}

func takeLock(ctx context.Context, f *os.File) error {
	for {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// forgetSignIn deletes what grew from a key that is no longer used.
func forgetSignIn(dir, key string) {
	sum := sha256.Sum256([]byte(key))
	path := filepath.Join(dir, "signins", hex.EncodeToString(sum[:])+".json")
	os.Remove(path)
	os.Remove(path + ".lock")
}
