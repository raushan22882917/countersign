package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// signIn keeps the short-lived key it was given until shortly before it ends.
type signIn struct {
	mu         sync.Mutex
	key, token string
	until      time.Time
}

func (s *signIn) get(key string, fetch func() (string, int, error)) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && s.key == key && time.Now().Before(s.until) {
		return s.token, nil
	}
	token, seconds, err := fetch()
	if err != nil {
		return "", err
	}
	s.key, s.token, s.until = key, token, time.Now().Add(time.Duration(seconds)*time.Second-2*time.Minute)
	return token, nil
}

func fetchToken(ctx context.Context, h *http.Client, name, address string, form url.Values) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	v, err := askToken(h, name, req)
	return v.Token, v.Expires, err
}

type tokenAnswer struct {
	Token   string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Error   string `json:"error"`
}

func askToken(h *http.Client, name string, req *http.Request) (v tokenAnswer, err error) {
	res, err := h.Do(req)
	if err != nil {
		return v, errors.New(name + " sign-in could not be reached")
	}
	defer res.Body.Close()
	json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v)
	if res.StatusCode != 200 || v.Token == "" {
		return tokenAnswer{}, fmt.Errorf("%s refused the key (%s)", name, strings.TrimSpace(fmt.Sprint(res.StatusCode, " ", v.Error)))
	}
	return v, nil
}

// googleAuth signs in with a service account's key file. The address is fixed,
// whatever the file says.
func googleAuth(h *http.Client) func(context.Context, string) (string, error) {
	return googleSignIn(h, "https://www.googleapis.com/auth/cloud-platform", "")
}

// googleSignIn asks for one scope, and acts as a person if "as" names one.
func googleSignIn(h *http.Client, scope, as string) func(context.Context, string) (string, error) {
	const address = "https://oauth2.googleapis.com/token"
	s := &signIn{}
	return func(ctx context.Context, key string) (string, error) {
		return s.get(key, func() (string, int, error) {
			var k struct {
				ID    string `json:"private_key_id"`
				Key   string `json:"private_key"`
				Email string `json:"client_email"`
			}
			bad := errors.New("the Google key file is damaged")
			if json.Unmarshal([]byte(key), &k) != nil || k.Email == "" {
				return "", 0, bad
			}
			block, _ := pem.Decode([]byte(k.Key))
			if block == nil {
				return "", 0, bad
			}
			parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			private, ok := parsed.(*rsa.PrivateKey)
			if err != nil || !ok {
				return "", 0, bad
			}
			part := func(v any) string {
				b, _ := json.Marshal(v)
				return base64.RawURLEncoding.EncodeToString(b)
			}
			now := time.Now().Unix()
			claims := map[string]any{"iss": k.Email, "scope": scope, "aud": address, "iat": now, "exp": now + 3600}
			if as != "" {
				claims["sub"] = as
			}
			text := part(map[string]string{"alg": "RS256", "typ": "JWT", "kid": k.ID}) + "." +
				part(claims)
			sum := sha256.Sum256([]byte(text))
			sig, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, sum[:])
			if err != nil {
				return "", 0, bad
			}
			return fetchToken(ctx, h, "Google", address, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
				"assertion": {text + "." + base64.RawURLEncoding.EncodeToString(sig)}})
		})
	}
}

var azureKey = regexp.MustCompile(`^([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}):([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}):(\S+)$`)

// azureAuth signs in with one line, TENANT:APP:SECRET.
func azureAuth(h *http.Client) func(context.Context, string) (string, error) {
	return azureSignIn(h, "https://management.azure.com/.default")
}

func azureSignIn(h *http.Client, scope string) func(context.Context, string) (string, error) {
	s := &signIn{}
	return func(ctx context.Context, key string) (string, error) {
		m := azureKey.FindStringSubmatch(key)
		if m == nil {
			return "", errors.New("the Azure key file is damaged")
		}
		return s.get(key, func() (string, int, error) {
			return fetchToken(ctx, h, "Azure", "https://login.microsoftonline.com/"+m[1]+"/oauth2/v2.0/token",
				url.Values{"grant_type": {"client_credentials"}, "client_id": {m[2]}, "client_secret": {m[3]}, "scope": {scope}})
		})
	}
}
