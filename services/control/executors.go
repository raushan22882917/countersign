package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"countersign/packages/core"
)

func executorID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return "exe_" + hex.EncodeToString(h[:10])
}

func (s *Server) addExecutor(ctx context.Context, name, publicKey string) (string, error) {
	pub, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", errors.New("the public key is not valid")
	}
	id := executorID(pub)
	return id, s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO executors(id,name,public_key) VALUES ($1,$2,$3) ON CONFLICT (id) DO UPDATE SET name=$2`, id, name, publicKey); err != nil {
			return err
		}
		return s.record(ctx, tx, "executor.added", M{"executor": id, "name": name})
	})
}

// executor authenticates a signed call and returns its body.
func (s *Server) executor(r *http.Request) (string, ed25519.PublicKey, []byte, error) {
	deny := fail(401, "The executor signature is not valid.")
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 256<<10))
	if err != nil {
		return "", nil, nil, fail(400, "The body is too large.")
	}
	id, ts, nonce := r.Header.Get("X-Executor"), r.Header.Get("X-Timestamp"), r.Header.Get("X-Nonce")
	n, _ := strconv.ParseInt(ts, 10, 64)
	at := time.Unix(n, 0)
	if len(nonce) < 16 || len(nonce) > 64 {
		return "", nil, nil, deny
	}
	if d := time.Since(at); d > time.Minute || d < -time.Minute {
		return "", nil, nil, fail(401, "The clock on this computer is wrong. Set it and try again.")
	}
	var stored string
	var removed bool
	err = s.db.QueryRow(r.Context(), `SELECT public_key, removed_at IS NOT NULL FROM executors WHERE id=$1`, id).Scan(&stored, &removed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, deny
	} else if err != nil {
		return "", nil, nil, err
	}
	pub, _ := base64.StdEncoding.DecodeString(stored)
	sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Signature"))
	if !ed25519.Verify(pub, core.ExecutorMessage(r.Method, r.URL.RequestURI(), ts, nonce, body), sig) {
		return "", nil, nil, deny
	}
	if removed {
		return "", nil, nil, fail(410, "This computer was removed in the dashboard. Join again with a new code.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.seen {
		if time.Since(t) > 3*time.Minute {
			delete(s.seen, k)
		}
	}
	if _, used := s.seen[id+nonce]; used {
		return "", nil, nil, deny
	}
	s.seen[id+nonce] = time.Now()
	return id, pub, body, nil
}

func decode(body []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fail(400, "The request body is not valid.")
	}
	return nil
}

var accountName = regexp.MustCompile(`^[a-z]{2,30}:[A-Za-z0-9._/-]{1,200}$`)

// joinRoutes let a user's own computer register. Keys to connected systems stay
// on that computer; nothing here can receive one.
func (s *Server) joinRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	// Makes a code that lets one computer register itself. Only its public key ever arrives here.
	h("POST /v1/executors/invites", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in struct {
			Name string `json:"name"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
			return fail(422, "Give the computer a name of up to 60 characters.")
		}
		code, th := newToken("join")
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO executor_invites VALUES ($1,$2,$3,$4)`, th, in.Name, c.ID, time.Now().Add(24*time.Hour)); err != nil {
				return err
			}
			return s.record(ctx, tx, "executor.invited", M{"name": in.Name, "by": c.ID})
		})
		if err != nil {
			return err
		}
		return send(w, 201, M{"code": code})
	})

	h("POST /v1/executors/join", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 20); err != nil {
			return err
		}
		var in struct {
			Code      string `json:"code"`
			PublicKey string `json:"public_key"`
			Signature string `json:"signature"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		pub, err := base64.StdEncoding.DecodeString(in.PublicKey)
		sig, _ := base64.StdEncoding.DecodeString(in.Signature)
		if err != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, core.JoinMessage(in.Code, in.PublicKey), sig) {
			return fail(400, "The key of this computer is not valid.")
		}
		id, ctx := executorID(pub), r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var name, by string
			err := tx.QueryRow(ctx, `UPDATE executor_invites SET used_at=now() WHERE token_hash=$1 AND used_at IS NULL AND expires_at>now()
				AND EXISTS (SELECT 1 FROM principals p WHERE p.id=created_by AND p.is_admin AND NOT p.disabled) RETURNING name, created_by`, hash(in.Code)).Scan(&name, &by)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(400, "This code does not work. It works once, for 24 hours. Create a new one in the dashboard.")
			} else if err != nil {
				return err
			}
			t, err := tx.Exec(ctx, `INSERT INTO executors(id,name,public_key,own) VALUES ($1,$2,$3,true)
				ON CONFLICT (id) DO UPDATE SET name=$2, removed_at=NULL WHERE executors.own`, id, name, in.PublicKey)
			if err != nil {
				return err
			}
			if t.RowsAffected() != 1 {
				return fail(409, "This key belongs to the server's own executor.")
			}
			return s.record(ctx, tx, "executor.added", M{"executor": id, "name": name, "by": by})
		})
		if err != nil {
			return err
		}
		return send(w, 201, M{"executor": id, "org": s.org, "approver": s.cfg.Approver})
	})

	// For a computer that was lost or is no longer used. It takes effect at once.
	h("POST /v1/executors/{id}/remove", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		id, ctx := r.PathValue("id"), r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var name string
			if err := tx.QueryRow(ctx, `UPDATE executors SET removed_at=now(), accounts='{}', health=NULL, last_seen_at=NULL WHERE id=$1 AND own AND removed_at IS NULL RETURNING name`, id).Scan(&name); err != nil {
				return err
			}
			if err := s.noteAccounts(ctx, tx, id, nil); err != nil {
				return err
			}
			return s.record(ctx, tx, "executor.removed", M{"executor": id, "name": name, "by": c.ID})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
}

func (s *Server) executorRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	s.joinRoutes(h)
	h("POST /v1/executor/hello", func(w http.ResponseWriter, r *http.Request) error {
		id, _, body, err := s.executor(r)
		if err != nil {
			return err
		}
		var in struct {
			Accounts    map[string][]string `json:"accounts"`
			TrustHash   string              `json:"trust_hash"`
			TrustedKeys int                 `json:"trusted_keys"`
			Version     string              `json:"version"`
			Slack       bool                `json:"slack"`
			Health      *core.Health        `json:"health"`
			Bots        []core.Bot          `json:"bots"`
		}
		if err := decode(body, &in); err != nil {
			return err
		}
		if len(in.Accounts) > 200 {
			return fail(422, "One computer can hold 200 connections.")
		}
		for a := range in.Accounts {
			if !accountName.MatchString(a) {
				return fail(422, "An account name is not valid.")
			}
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var old string
			if err := tx.QueryRow(ctx, `SELECT trust_hash FROM executors WHERE id=$1 FOR UPDATE`, id).Scan(&old); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE executors SET accounts=$2, trust_hash=$3, trusted_keys=$4, version=$5, slack=$6, last_seen_at=now() WHERE id=$1`, id, in.Accounts, in.TrustHash, in.TrustedKeys, in.Version, in.Slack); err != nil {
				return err
			}
			if err := s.noteAccounts(ctx, tx, id, in.Accounts); err != nil {
				return err
			}
			if err := s.noteHealth(ctx, tx, id, in.Health); err != nil {
				return err
			}
			if err := s.noteBots(ctx, tx, id, in.Bots); err != nil {
				return err
			}
			if old == in.TrustHash {
				return nil
			}
			return s.record(ctx, tx, "executor.trust_changed", M{"executor": id, "trust_hash": in.TrustHash, "trusted_keys": in.TrustedKeys})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"org": s.org})
	})

	h("GET /v1/executor/work", func(w http.ResponseWriter, r *http.Request) error {
		id, _, _, err := s.executor(r)
		if err != nil {
			return err
		}
		var out M
		ctx := r.Context()
		err = s.longPoll(ctx, pageWait(r), func() (bool, error) {
			// A computer with a key gate says what it already refuses, and hears of a change at once.
			if q := r.URL.Query(); q.Has("gate") {
				frozen, err := s.frozenBots(ctx, id)
				if err != nil {
					return false, err
				}
				if strings.Join(frozen, ",") != q.Get("gate") {
					out = M{"kind": "gate", "frozen": frozen}
					return true, nil
				}
			}
			var req, state, typ, account string
			var params json.RawMessage
			var envelope *string
			err := s.db.QueryRow(ctx, `SELECT id, state, type, account, parameters, envelope FROM requests
				WHERE executor_id=$1 AND (state='preparing' OR (state='approved' AND execute_by>now())) ORDER BY updated_at LIMIT 1`, id).
				Scan(&req, &state, &typ, &account, &params, &envelope)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			} else if err != nil {
				return false, err
			}
			if state == "preparing" {
				out = M{"kind": "inspect", "request_id": req, "type": typ, "account": account, "parameters": params}
				return true, nil
			}
			rows, err := s.db.Query(ctx, `SELECT person_id, verdict, assertion FROM approvals WHERE request_id=$1`, req)
			if err != nil {
				return false, err
			}
			approvals, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a core.Approval, err error) {
				return a, row.Scan(&a.Person, &a.Verdict, &a.Assertion)
			})
			var permit string
			if err == nil {
				err = s.db.QueryRow(ctx, `SELECT id FROM permits WHERE request_id=$1`, req).Scan(&permit)
			}
			out = M{"kind": "execute", "request_id": req, "permit_id": permit, "envelope": envelope, "approvals": approvals}
			return true, err
		})
		if err != nil {
			return err
		}
		if out == nil {
			out = M{"kind": "none"}
		}
		return send(w, 200, out)
	})

	h("POST /v1/executor/inspections", func(w http.ResponseWriter, r *http.Request) error {
		id, _, body, err := s.executor(r)
		if err != nil {
			return err
		}
		var in struct {
			RequestID string            `json:"request_id"`
			Facts     map[string]string `json:"facts"`
			Error     string            `json:"error"`
		}
		if err := decode(body, &in); err != nil {
			return err
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if in.Error == "" {
				return s.seal(ctx, tx, in.RequestID, id, in.Facts)
			}
			t, err := tx.Exec(ctx, `UPDATE requests SET state='failed', detail=$3, updated_at=now() WHERE id=$1 AND executor_id=$2 AND state='preparing'`, in.RequestID, id, clip(in.Error))
			if err != nil || t.RowsAffected() == 0 {
				return err
			}
			return s.record(ctx, tx, "request.failed", M{"request": in.RequestID, "detail": clip(in.Error)})
		})
		if err != nil {
			return err
		}
		s.changed()
		if in.Error == "" {
			s.notify(in.RequestID)
		}
		return send(w, 200, M{"ok": true})
	})

	// Consumes the permit. This is the last chance for a cancel or lockdown to win.
	h("POST /v1/permits/{id}/redeem", func(w http.ResponseWriter, r *http.Request) error {
		id, _, _, err := s.executor(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if err := s.stopped(ctx, tx); err != nil {
				return err
			}
			var req, requester, person string
			err := tx.QueryRow(ctx, `SELECT r.id, r.requester_id, r.person_id FROM requests r JOIN permits p ON p.request_id=r.id
				WHERE p.id=$1 AND p.executor_id=$2 AND p.consumed_at IS NULL AND p.expires_at>now() AND r.state='approved' FOR UPDATE`, r.PathValue("id"), id).Scan(&req, &requester, &person)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(409, "This permit is used, expired or cancelled.")
			} else if err != nil {
				return err
			}
			if err := s.locked(ctx, tx, requester, person); err != nil {
				return err
			}
			if _, frozen, err := s.limitsOf(ctx, tx, requester); err != nil {
				return err
			} else if frozen {
				return fail(423, "This agent is frozen.")
			}
			if _, err := tx.Exec(ctx, `UPDATE permits SET consumed_at=now() WHERE id=$1`, r.PathValue("id")); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE requests SET state='executing', updated_at=now() WHERE id=$1`, req); err != nil {
				return err
			}
			return s.record(ctx, tx, "permit.redeemed", M{"request": req, "executor": id})
		})
		if err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"ok": true})
	})

	h("POST /v1/executor/receipts", func(w http.ResponseWriter, r *http.Request) error {
		id, pub, body, err := s.executor(r)
		if err != nil {
			return err
		}
		var in struct {
			Receipt   string `json:"receipt"`
			Signature string `json:"signature"`
		}
		if err := decode(body, &in); err != nil {
			return err
		}
		sig, _ := base64.StdEncoding.DecodeString(in.Signature)
		if !ed25519.Verify(pub, []byte("countersign/v1/receipt\n"+in.Receipt), sig) {
			return fail(400, "The receipt signature is not valid.")
		}
		var rc core.Receipt
		if err := decode([]byte(in.Receipt), &rc); err != nil {
			return err
		}
		if !slices.Contains([]string{"succeeded", "failed", "refused", "unknown"}, rc.State) {
			return fail(400, "Unknown receipt state.")
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var state string
			err := tx.QueryRow(ctx, `SELECT state FROM requests WHERE id=$1 AND executor_id=$2 AND digest=$3 FOR UPDATE`, rc.RequestID, id, rc.Digest).Scan(&state)
			if err != nil {
				return err
			}
			// A refusal happens before the permit is used; everything else after.
			ok := rc.State == "refused" && state == "approved" || rc.State != "refused" && (state == "executing" || state == "unknown")
			if !ok {
				return nil // already recorded, so a repeated delivery is harmless
			}
			next := rc.State
			if next == "refused" {
				next = "failed"
			}
			if _, err := tx.Exec(ctx, `UPDATE requests SET state=$2, detail=$3, updated_at=now() WHERE id=$1`, rc.RequestID, next, clip(rc.Detail)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO executions(request_id,receipt,signature) VALUES ($1,$2,$3) ON CONFLICT (request_id) DO UPDATE SET receipt=$2, signature=$3`, rc.RequestID, in.Receipt, in.Signature); err != nil {
				return err
			}
			return s.record(ctx, tx, "execution.receipt", M{"request": rc.RequestID, "receipt": in.Receipt, "signature": in.Signature})
		})
		if err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"ok": true})
	})

	// Offers one key for the operator to accept. The operator compares the
	// fingerprint with the approver's own screen, so this answer is not trusted.
	h("GET /v1/executor/keys/{fingerprint}", func(w http.ResponseWriter, r *http.Request) error {
		if _, _, _, err := s.executor(r); err != nil {
			return err
		}
		var k core.TrustedKey
		err := s.db.QueryRow(r.Context(), `SELECT p.id, p.name, a.credential_id, a.public_key FROM authenticators a JOIN principals p ON p.id=a.principal_id
			WHERE a.fingerprint=$1 AND a.site='approver' AND a.revoked_at IS NULL`, r.PathValue("fingerprint")).Scan(&k.Person, &k.Name, &k.CredentialID, &k.PublicKey)
		if err != nil {
			return err
		}
		return send(w, 200, k)
	})
}

func clip(s string) string {
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}
