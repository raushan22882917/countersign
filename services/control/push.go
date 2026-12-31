package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"countersign/packages/core"
)

// Web Push (RFC 8030, 8291 and 8292). A push only says that something waits. It
// cannot approve anything, and the app shows the request again from its signed
// envelope before a passkey is used.

type device struct {
	Endpoint     string
	P256dh, Auth []byte
}

// pushHost limits where this server will send, so that a device address cannot
// be used to reach internal services.
func pushHost(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(endpoint) > 1000 {
		return false
	}
	h := u.Hostname()
	return h == "fcm.googleapis.com" || h == "updates.push.services.mozilla.com" ||
		strings.HasSuffix(h, ".push.apple.com") || strings.HasSuffix(h, ".notify.windows.com")
}

func (s *Server) loadPushKey(ctx context.Context) error {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	raw, err := k.Bytes()
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO settings VALUES ('push_key',$1) ON CONFLICT DO NOTHING`, core.B64.EncodeToString(raw)); err != nil {
		return err
	}
	var saved string
	if err := s.db.QueryRow(ctx, `SELECT value FROM settings WHERE key='push_key'`).Scan(&saved); err != nil {
		return err
	}
	if raw, err = core.B64.DecodeString(saved); err != nil {
		return err
	}
	s.pushKey, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	return err
}

func (s *Server) pushPublic() string {
	b, _ := s.pushKey.PublicKey.Bytes()
	return core.B64.EncodeToString(b)
}

// vapid proves to the push service which server is sending.
func (s *Server) vapid(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims, _ := json.Marshal(M{"aud": u.Scheme + "://" + u.Host, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": s.cfg.Dashboard.Origin})
	signed := core.B64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + core.B64.EncodeToString(claims)
	h := sha256.Sum256([]byte(signed))
	a, b, err := ecdsa.Sign(rand.Reader, s.pushKey, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	a.FillBytes(sig[:32])
	b.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + core.B64.EncodeToString(sig) + ", k=" + s.pushPublic(), nil
}

// sealPush encrypts for one device, so the push service cannot read the text.
func sealPush(d device, plain []byte, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	theirs, err := ecdh.P256().NewPublicKey(d.P256dh)
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(theirs)
	if err != nil {
		return nil, err
	}
	pub := own.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, d.Auth, "WebPush: info\x00"+string(d.P256dh)+string(pub), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32(bytes.Clone(salt), 4096)
	out = append(append(out, byte(len(pub))), pub...)
	return gcm.Seal(out, nonce, append(bytes.Clone(plain), 2), nil), nil
}

var errGone = errors.New("the device no longer accepts notifications")

var pushClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *Server) push(ctx context.Context, d device, ttl time.Duration, msg M) error {
	plain, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := sealPush(d, plain, own, salt)
	if err != nil {
		return err
	}
	auth, err := s.vapid(d.Endpoint)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", d.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(int(ttl.Seconds()))) // late news is worse than none
	req.Header.Set("Urgency", "high")
	res, err := pushClient.Do(req)
	if err != nil {
		return errors.New("the push service could not be reached")
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode == 404 || res.StatusCode == 410 {
		if _, err := s.db.Exec(ctx, `DELETE FROM push_devices WHERE endpoint=$1`, d.Endpoint); err != nil {
			return err
		}
		return errGone
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("the push service answered %d", res.StatusCode)
	}
	return nil
}

// pushRequest tells everyone who could decide this request, and nobody else.
func (s *Server) pushRequest(ctx context.Context, id string) error {
	rows, err := s.db.Query(ctx, `SELECT d.endpoint, d.p256dh, d.auth FROM push_devices d JOIN principals p ON p.id=d.principal_id
		JOIN requests r ON r.id=$1 WHERE r.state='pending' AND NOT p.disabled AND p.id<>r.person_id
		AND p.groups && ARRAY(SELECT jsonb_array_elements_text(r.rule->'groups'))
		AND EXISTS (SELECT 1 FROM authenticators a WHERE a.principal_id=p.id AND a.site='approver' AND a.revoked_at IS NULL)`, id)
	if err != nil {
		return err
	}
	devices, err := pgx.CollectRows(rows, pgx.RowToStructByPos[device])
	if err != nil || len(devices) == 0 {
		return err
	}
	var typ, account string
	var by time.Time
	if err := s.db.QueryRow(ctx, `SELECT type, account, decide_by FROM requests WHERE id=$1`, id).Scan(&typ, &account, &by); err != nil {
		return err
	}
	for _, d := range devices {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.push(ctx, d, max(time.Until(by), 0), M{"id": id, "type": typ, "account": account}); err != nil && !errors.Is(err, errGone) {
				slog.Warn("push notification failed", "err", err)
			}
		}()
	}
	return nil
}

func (s *Server) pushRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	approver := func(r *http.Request) (*Caller, error) {
		c, err := s.person(r)
		if err == nil && c.Site != "approver" {
			return nil, fail(403, "Notifications are set up in the approvals app.")
		}
		return c, err
	}
	h("GET /v1/push-key", func(w http.ResponseWriter, r *http.Request) error { return send(w, 200, M{"key": s.pushPublic()}) })

	h("POST /v1/me/devices", func(w http.ResponseWriter, r *http.Request) error {
		c, err := approver(r)
		if err != nil {
			return err
		}
		var in struct {
			Endpoint string `json:"endpoint"`
			P256dh   string `json:"p256dh"`
			Auth     string `json:"auth"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		key, e1 := core.B64.DecodeString(in.P256dh)
		auth, e2 := core.B64.DecodeString(in.Auth)
		_, e3 := ecdh.P256().NewPublicKey(key)
		if e1 != nil || e2 != nil || e3 != nil || len(auth) != 16 || !pushHost(in.Endpoint) {
			return fail(422, "This browser's notification service is not supported.")
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO push_devices(endpoint,principal_id,p256dh,auth) VALUES ($1,$2,$3,$4)
				ON CONFLICT (endpoint) DO UPDATE SET principal_id=$2, p256dh=$3, auth=$4, created_at=now()`, in.Endpoint, c.ID, key, auth); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE principal_id=$1 AND endpoint NOT IN (SELECT endpoint FROM push_devices WHERE principal_id=$1 ORDER BY created_at DESC LIMIT 10)`, c.ID)
			return err
		})
		if err != nil {
			return err
		}
		return send(w, 201, M{"ok": true})
	})

	h("POST /v1/me/devices/remove", func(w http.ResponseWriter, r *http.Request) error {
		c, err := approver(r)
		if err != nil {
			return err
		}
		var in struct {
			Endpoint string `json:"endpoint"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if _, err := s.db.Exec(r.Context(), `DELETE FROM push_devices WHERE endpoint=$1 AND principal_id=$2`, in.Endpoint, c.ID); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	h("POST /v1/me/devices/test", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		c, err := approver(r)
		if err != nil {
			return err
		}
		var in struct {
			Endpoint string `json:"endpoint"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		var d device
		if err := s.db.QueryRow(r.Context(), `SELECT endpoint, p256dh, auth FROM push_devices WHERE endpoint=$1 AND principal_id=$2`, in.Endpoint, c.ID).Scan(&d.Endpoint, &d.P256dh, &d.Auth); err != nil {
			return err
		}
		if err := s.push(r.Context(), d, time.Minute, M{"test": true}); err != nil {
			slog.Warn("test notification failed", "err", err)
			return fail(502, "The test did not go through. Turn notifications off and on, then try again.")
		}
		return send(w, 200, M{"ok": true})
	})
}
