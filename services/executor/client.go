package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// client calls one provider's JSON API with a key read from a file each time,
// so a replaced key works without a restart.
type client struct {
	name, base, tokenFile string
	headers               map[string]string
	keyHeader             string                                                // where the key goes, if not in Authorization
	scheme                string                                                // the word before the key, "Bearer" if empty
	auth                  func(ctx context.Context, key string) (string, error) // turns the key into a short-lived one
	http                  *http.Client
}

// mergePatch is a JSON body that names only what changes.
type mergePatch map[string]any

func newClient(name, base, tokenFile string, headers map[string]string) *client {
	return &client{name: name, base: base, tokenFile: tokenFile, headers: headers, http: &http.Client{Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) key() (string, error) {
	b, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return "", fmt.Errorf("the %s key file cannot be read", c.name)
	}
	return strings.TrimSpace(string(b)), nil
}

// call sends one request, once. change says whether it may alter something: then
// anything but a clear refusal is an unknown outcome.
func (c *client) call(ctx context.Context, method, path string, in, out any) (int, error) {
	return c.send(ctx, method, path, in, out, method != http.MethodGet)
}

func (c *client) send(ctx context.Context, method, path string, in, out any, change bool) (int, error) {
	key, err := c.key()
	if err != nil {
		return 0, err
	}
	var body io.Reader
	kind := "application/json"
	if form, ok := in.(url.Values); ok {
		body, kind = strings.NewReader(form.Encode()), "application/x-www-form-urlencoded"
	} else if in != nil {
		if _, ok := in.(mergePatch); ok {
			kind = "application/merge-patch+json"
		}
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, err
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if in != nil {
		req.Header.Set("Content-Type", kind)
	}
	if c.auth != nil {
		// Signing in changes nothing, so a failure here is a plain failure.
		if key, err = c.auth(ctx, key); err != nil {
			return 0, err
		}
	}
	if c.keyHeader != "" {
		req.Header.Set(c.keyHeader, key)
	} else {
		scheme := c.scheme
		if scheme == "" {
			scheme = "Bearer"
		}
		req.Header.Set("Authorization", scheme+" "+key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if !change {
			return 0, errors.New(c.name + " could not be reached")
		}
		return 0, fmt.Errorf("%w: %s did not answer", errUnknown, c.name)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if change && (res.StatusCode >= 500 || res.StatusCode == http.StatusRequestTimeout) {
		return res.StatusCode, fmt.Errorf("%w: %s answered %d", errUnknown, c.name, res.StatusCode)
	}
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("%s answered %d", c.name, res.StatusCode)
	}
	if out == nil {
		return res.StatusCode, nil
	}
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		err = errors.New(c.name + " sent an answer that could not be read")
		if change {
			err = fmt.Errorf("%w: %s", errUnknown, err)
		}
	}
	return res.StatusCode, err
}
