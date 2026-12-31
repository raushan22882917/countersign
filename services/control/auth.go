package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"countersign/packages/core"
)

type Caller struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Groups   []string `json:"groups"`
	IsAdmin  bool     `json:"is_admin"`
	Site     string   `json:"site"`      // dashboard, approver or token
	PersonID string   `json:"person_id"` // for an agent, the person who owns it
	Person   string   `json:"person"`
}

// clientName is what the client says it is. It is shown as status, never trusted.
var clientName = regexp.MustCompile(`^countersign \((claude|codex|cursor|grok|copilot|gemini|antigravity|devin|opencode|kiro)\)$`)

const cookieName = "countersign_session"

func (s *Server) site(name string) core.Site {
	if name == "approver" {
		return s.cfg.Approver
	}
	return s.cfg.Dashboard
}

func (s *Server) siteFor(r *http.Request) (string, error) {
	switch r.Header.Get("Origin") {
	case s.cfg.Approver.Origin:
		return "approver", nil
	case s.cfg.Dashboard.Origin:
		return "dashboard", nil
	}
	return "", fail(403, "This page is not allowed to sign in.")
}

func (s *Server) caller(r *http.Request) (*Caller, error) {
	c := &Caller{}
	const cols = `p.id, p.kind, p.name, p.groups, p.is_admin, o.id, o.name`
	const from = ` principals p JOIN principals o ON o.id = COALESCE(p.owner_id, p.id) WHERE NOT p.disabled AND NOT o.disabled `
	scan := []any{&c.ID, &c.Kind, &c.Name, &c.Groups, &c.IsAdmin, &c.PersonID, &c.Person}
	ctx := r.Context()
	var err error
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		if strings.HasPrefix(t, "agt_") {
			c.Site = "token"
			err = s.db.QueryRow(ctx, `SELECT `+cols+` FROM`+from+`AND p.token_hash=$1 AND token_live(p)`, hash(t)).Scan(scan...)
			if err == nil {
				_, err = s.db.Exec(ctx, `UPDATE principals SET token_used_at=now() WHERE id=$1 AND (token_used_at IS NULL OR token_used_at<now()-interval '1 minute')`, c.ID)
			}
		} else {
			c.Site = "approver"
			err = s.db.QueryRow(ctx, `SELECT `+cols+` FROM`+from+`AND p.id=(SELECT principal_id FROM sessions WHERE token_hash=$1 AND site='approver' AND expires_at>now())`, hash(t)).Scan(scan...)
		}
	} else if ck, e := r.Cookie(cookieName); e == nil {
		// Cookies are SameSite=Strict; the origin check covers sibling subdomains.
		if r.Method != http.MethodGet && r.Header.Get("Origin") != s.cfg.Dashboard.Origin {
			return nil, fail(403, "This request came from another site.")
		}
		c.Site = "dashboard"
		err = s.db.QueryRow(ctx, `SELECT `+cols+` FROM`+from+`AND p.id=(SELECT principal_id FROM sessions WHERE token_hash=$1 AND site='dashboard' AND `+liveSession+`)`, hash(ck.Value)).Scan(scan...)
		if err == nil {
			_, err = s.db.Exec(ctx, `UPDATE sessions SET last_seen_at=now() WHERE token_hash=$1 AND (last_seen_at IS NULL OR last_seen_at<now()-interval '1 minute')`, hash(ck.Value))
		}
	} else {
		return nil, fail(401, "Sign in first.")
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fail(401, "Your session has ended. Sign in again.")
	}
	if m := clientName.FindStringSubmatch(r.UserAgent()); err == nil && c.Site == "token" && m != nil {
		_, err = s.db.Exec(ctx, `INSERT INTO agent_clients VALUES ($1,$2) ON CONFLICT (principal_id, client) DO UPDATE SET last_seen_at=now()`, c.ID, m[1])
	}
	return c, err
}

func (s *Server) person(r *http.Request) (*Caller, error) {
	c, err := s.caller(r)
	if err == nil && c.Kind != "person" {
		return nil, fail(403, "Only a person can do this.")
	}
	return c, err
}

func (s *Server) admin(r *http.Request) (*Caller, error) {
	c, err := s.caller(r)
	if err == nil && (!c.IsAdmin || c.Site != "dashboard") {
		return nil, fail(403, "Only an administrator can do this.")
	}
	return c, err
}

func (s *Server) takeNonce(ctx context.Context, tx pgx.Tx, nonce, purpose, site string) error {
	t, err := tx.Exec(ctx, `DELETE FROM auth_nonces WHERE nonce=$1 AND purpose=$2 AND site=$3 AND expires_at>now()`, nonce, purpose, site)
	if err == nil && t.RowsAffected() != 1 {
		return fail(400, "This attempt expired. Try again.")
	}
	return err
}

func (s *Server) startSession(ctx context.Context, tx pgx.Tx, w http.ResponseWriter, r *http.Request, principal, site string) (string, error) {
	ttl := 12 * time.Hour
	if site == "approver" {
		ttl = time.Hour
	}
	tok, th := newToken("ses")
	if _, err := tx.Exec(ctx, `INSERT INTO sessions(token_hash,principal_id,site,expires_at,device,created_at,last_seen_at,verified_at) VALUES ($1,$2,$3,$4,$5,now(),now(),now())`, th, principal, site, time.Now().Add(ttl), deviceName(r.UserAgent())); err != nil {
		return "", err
	}
	if err := s.record(ctx, tx, "session.started", M{"person": principal, "site": site, "device": deviceName(r.UserAgent())}); err != nil {
		return "", err
	}
	if site == "dashboard" {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
			Secure: strings.HasPrefix(s.cfg.Dashboard.Origin, "https:"), MaxAge: int(ttl.Seconds())})
		return "", nil // the dashboard never sees its own token
	}
	return tok, nil
}

func (s *Server) newInvite(ctx context.Context, tx pgx.Tx, principal, site string) (string, error) {
	tok, th := newToken("inv")
	_, err := tx.Exec(ctx, `INSERT INTO invites VALUES ($1,$2,$3,$4)`, th, principal, site, time.Now().Add(24*time.Hour))
	path := "/enrol/#"
	if site == "approver" {
		path = "/#enrol="
	}
	// The secret is after '#', so it is never sent in a request or written to a log.
	return s.site(site).Origin + path + tok, err
}

func (s *Server) authRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("POST /v1/auth/options", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		var in struct{ Purpose, Invite string }
		if err := read(r, &in); err != nil {
			return err
		}
		site, err := s.siteFor(r)
		if err != nil {
			return err
		}
		out := M{"rp_id": s.site(site).RPID}
		switch in.Purpose {
		case core.PurposeSignIn:
		case core.PurposeEnrol:
			var id, name string
			err := s.db.QueryRow(r.Context(), `SELECT p.id, p.name FROM invites i JOIN principals p ON p.id=i.principal_id
				WHERE i.token_hash=$1 AND i.site=$2 AND i.used_at IS NULL AND i.expires_at>now() AND NOT p.disabled`, hash(in.Invite), site).Scan(&id, &name)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(400, "This link has expired or was already used. Ask for a new one.")
			} else if err != nil {
				return err
			}
			out["person"], out["name"] = id, name
		default:
			return fail(400, "Unknown purpose.")
		}
		nonce := rand.Text()
		if _, err := s.db.Exec(r.Context(), `INSERT INTO auth_nonces VALUES ($1,$2,$3,now()+interval '5 minutes')`, nonce, in.Purpose, site); err != nil {
			return err
		}
		out["nonce"] = nonce
		return send(w, 200, out)
	})

	h("POST /v1/auth/enrol", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		var in struct {
			Nonce     string         `json:"nonce"`
			Invite    string         `json:"invite"`
			PublicKey string         `json:"public_key"`
			Assertion core.Assertion `json:"assertion"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		site, err := s.siteFor(r)
		if err != nil {
			return err
		}
		var tok, person string
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if err := s.takeNonce(ctx, tx, in.Nonce, core.PurposeEnrol, site); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, `UPDATE invites SET used_at=now() WHERE token_hash=$1 AND site=$2 AND used_at IS NULL AND expires_at>now() RETURNING principal_id`,
				hash(in.Invite), site).Scan(&person)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(400, "This link has expired or was already used. Ask for a new one.")
			} else if err != nil {
				return err
			}
			if err := core.CheckEnrolment(in.PublicKey, in.Assertion, in.Nonce, s.site(site)); err != nil {
				return fail(400, "The passkey was not accepted: %v.", err)
			}
			fp := core.KeyFingerprint(person, in.Assertion.CredentialID, in.PublicKey)
			if _, err := tx.Exec(ctx, `INSERT INTO authenticators(credential_id,principal_id,site,public_key,fingerprint) VALUES ($1,$2,$3,$4,$5)`,
				in.Assertion.CredentialID, person, site, in.PublicKey, fp); err != nil {
				return err
			}
			if err := s.record(ctx, tx, "passkey.enrolled", M{"person": person, "site": site, "fingerprint": fp}); err != nil {
				return err
			}
			tok, err = s.startSession(ctx, tx, w, r, person, site)
			return err
		})
		if err != nil {
			return err
		}
		return send(w, 201, M{"token": tok, "person": person})
	})

	h("POST /v1/auth/signin", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		var in struct {
			Nonce     string         `json:"nonce"`
			Assertion core.Assertion `json:"assertion"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		site, err := s.siteFor(r)
		if err != nil {
			return err
		}
		var tok string
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if err := s.takeNonce(ctx, tx, in.Nonce, core.PurposeSignIn, site); err != nil {
				return err
			}
			var id, key string
			err := tx.QueryRow(ctx, `SELECT a.principal_id, a.public_key FROM authenticators a JOIN principals p ON p.id=a.principal_id
				WHERE a.credential_id=$1 AND a.site=$2 AND a.revoked_at IS NULL AND NOT p.disabled`, in.Assertion.CredentialID, site).Scan(&id, &key)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(401, "This passkey is not registered here.")
			} else if err != nil {
				return err
			}
			if err := core.CheckAssertion(key, in.Assertion, core.PurposeSignIn, in.Nonce, s.site(site)); err != nil {
				return fail(401, "Sign-in failed: %v.", err)
			}
			if site == "dashboard" {
				var admin bool
				if err := tx.QueryRow(ctx, `SELECT is_admin FROM principals WHERE id=$1`, id).Scan(&admin); err != nil {
					return err
				}
				if !admin {
					if err := s.paused(ctx, tx, id); err != nil {
						return err
					}
				}
			}
			tok, err = s.startSession(ctx, tx, w, r, id, site)
			return err
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"token": tok})
	})

	h("POST /v1/auth/signout", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.caller(r); err != nil {
			return err
		}
		t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if ck, err := r.Cookie(cookieName); err == nil && t == "" {
			t = ck.Value
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true})
		if _, err := s.db.Exec(r.Context(), `DELETE FROM sessions WHERE token_hash=$1`, hash(t)); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	h("GET /v1/me", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.caller(r)
		if err != nil {
			return err
		}
		rows, err := s.db.Query(r.Context(), `SELECT credential_id, public_key, fingerprint FROM authenticators WHERE principal_id=$1 AND site='approver' AND revoked_at IS NULL ORDER BY created_at`, c.ID)
		if err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		company, err := s.setting(r.Context(), s.db, "company")
		if err != nil {
			return err
		}
		return send(w, 200, M{"me": c, "approval_keys": keys, "approver_url": s.cfg.Approver.Origin, "company": company})
	})

	// A new approval key does nothing until the executor's operator accepts it.
	h("POST /v1/me/approval-link", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.person(r)
		if err != nil {
			return err
		}
		if c.Site != "dashboard" {
			return fail(403, "Open the dashboard to do this.")
		}
		if err := s.fresh(r); err != nil {
			return err
		}
		var link string
		err = s.tx(r.Context(), func(tx pgx.Tx) error {
			link, err = s.newInvite(r.Context(), tx, c.ID, "approver")
			return err
		})
		if err != nil {
			return err
		}
		return send(w, 201, M{"link": link})
	})
}
