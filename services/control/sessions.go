package main

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"countersign/packages/core"
)

// liveSession is true for a session that has not ended. The dashboard also ends
// one that nobody has used for two hours; an open page counts as use.
const liveSession = `(expires_at>now() AND (site<>'dashboard' OR last_seen_at IS NULL OR last_seen_at>now()-interval '2 hours'))`

// sessionID names a session without giving away anything that can be used as one.
const sessionID = `'sid_'||left(encode(sha256(token_hash),'hex'),24)`

// deviceName turns a browser's description of itself into a few words. A browser
// can lie about this, so it only helps people recognise their own devices.
func deviceName(ua string) string {
	first := func(pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(ua, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	browser := first("Edg", "Edge", "OPR/", "Opera", "Firefox/", "Firefox", "FxiOS", "Firefox", "CriOS", "Chrome", "Chrome/", "Chrome", "Safari/", "Safari")
	system := first("iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Mac OS X", "Mac", "Windows", "Windows", "CrOS", "Chromebook", "Linux", "Linux")
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser+system != "":
		return browser + system
	}
	return "Unknown device"
}

// fresh requires a passkey used in the last ten minutes on this dashboard
// session, so a stolen session or an unattended screen cannot change who has access.
func (s *Server) fresh(r *http.Request) error {
	ck, err := r.Cookie(cookieName)
	if err != nil {
		return fail(401, "Sign in first.")
	}
	var ok bool
	err = s.db.QueryRow(r.Context(), `SELECT COALESCE(verified_at>now()-interval '10 minutes', false) FROM sessions WHERE token_hash=$1 AND site='dashboard'`, hash(ck.Value)).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return fail(http.StatusPreconditionRequired, "Confirm it is you with your passkey.")
	}
	return nil
}

func (s *Server) freshAdmin(r *http.Request) (*Caller, error) {
	c, err := s.admin(r)
	if err == nil {
		err = s.fresh(r)
	}
	return c, err
}

func (s *Server) onDashboard(r *http.Request) (*Caller, error) {
	c, err := s.person(r)
	if err == nil && c.Site != "dashboard" {
		return nil, fail(403, "Open the dashboard to do this.")
	}
	return c, err
}

func (s *Server) sessionRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("POST /v1/auth/confirm", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		var in struct {
			Nonce     string         `json:"nonce"`
			Assertion core.Assertion `json:"assertion"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if err := s.takeNonce(ctx, tx, in.Nonce, core.PurposeSignIn, "dashboard"); err != nil {
				return err
			}
			var key string
			err := tx.QueryRow(ctx, `SELECT public_key FROM authenticators WHERE credential_id=$1 AND principal_id=$2 AND site='dashboard' AND revoked_at IS NULL`, in.Assertion.CredentialID, c.ID).Scan(&key)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(403, "Use a passkey that belongs to the person signed in here.")
			} else if err != nil {
				return err
			}
			if err := core.CheckAssertion(key, in.Assertion, core.PurposeSignIn, in.Nonce, s.site("dashboard")); err != nil {
				return fail(403, "The passkey was not accepted: %v.", err)
			}
			ck, err := r.Cookie(cookieName)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE sessions SET verified_at=now() WHERE token_hash=$1`, hash(ck.Value))
			return err
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	// A person sees their own devices. An administrator sees everyone's.
	h("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		ck, err := r.Cookie(cookieName)
		if err != nil {
			return err
		}
		rows, err := s.db.Query(r.Context(), `SELECT s.sid AS id, s.principal_id AS person_id, p.name AS person, s.site, s.device, s.created_at, s.last_seen_at, s.expires_at, s.token_hash=$2 AS current
			FROM (SELECT *, `+sessionID+` AS sid FROM sessions WHERE `+liveSession+`) s JOIN principals p ON p.id=s.principal_id WHERE (s.principal_id=$1 OR $3)
			ORDER BY s.token_hash=$2 DESC, s.principal_id=$1 DESC, p.name, s.last_seen_at DESC NULLS LAST LIMIT 200`, c.ID, hash(ck.Value), c.IsAdmin)
		if err != nil {
			return err
		}
		sessions, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		if rows, err = s.db.Query(r.Context(), `SELECT credential_id, site, fingerprint, created_at FROM authenticators WHERE principal_id=$1 AND revoked_at IS NULL ORDER BY site DESC, created_at`, c.ID); err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		var phones int
		if err := s.db.QueryRow(r.Context(), `SELECT count(*) FROM push_devices WHERE principal_id=$1`, c.ID).Scan(&phones); err != nil {
			return err
		}
		return send(w, 200, M{"sessions": sessions, "keys": keys, "notified_devices": phones})
	})

	// Ending access needs no fresh passkey: it can only make things safer.
	h("POST /v1/sessions/{id}/end", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var person, site, device string
			if err := tx.QueryRow(ctx, `DELETE FROM sessions WHERE `+sessionID+`=$1 AND (principal_id=$2 OR $3) RETURNING principal_id, site, device`, r.PathValue("id"), c.ID, c.IsAdmin).Scan(&person, &site, &device); err != nil {
				return err
			}
			return s.record(ctx, tx, "session.ended", M{"person": person, "site": site, "device": device, "by": c.ID})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	h("POST /v1/sessions/end-others", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		ck, err := r.Cookie(cookieName)
		if err != nil {
			return err
		}
		ctx, n := r.Context(), int64(0)
		err = s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `DELETE FROM sessions WHERE principal_id=$1 AND token_hash<>$2`, c.ID, hash(ck.Value))
			if n = t.RowsAffected(); err != nil || n == 0 {
				return err
			}
			return s.record(ctx, tx, "session.ended", M{"person": c.ID, "by": c.ID, "others": n})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"ended": n})
	})

	// Turns off a passkey, for example on a lost phone, and signs out where it was used.
	h("POST /v1/me/keys/revoke", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		if err := s.fresh(r); err != nil {
			return err
		}
		var in struct {
			CredentialID string `json:"credential_id"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		ck, err := r.Cookie(cookieName)
		if err != nil {
			return err
		}
		ctx := r.Context()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			// One lock per person, so two calls cannot remove the last two sign-in keys.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, c.ID); err != nil {
				return err
			}
			var site, fp string
			if err := tx.QueryRow(ctx, `UPDATE authenticators SET revoked_at=now() WHERE credential_id=$1 AND principal_id=$2 AND revoked_at IS NULL RETURNING site, fingerprint`, in.CredentialID, c.ID).Scan(&site, &fp); err != nil {
				return err
			}
			if site == "dashboard" {
				var left int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM authenticators WHERE principal_id=$1 AND site='dashboard' AND revoked_at IS NULL`, c.ID).Scan(&left); err != nil {
					return err
				}
				if left == 0 {
					return fail(409, "This is your only sign-in passkey. Without it you could not sign in again.")
				}
			} else if _, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE principal_id=$1`, c.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE principal_id=$1 AND site=$2 AND token_hash<>$3`, c.ID, site, hash(ck.Value)); err != nil {
				return err
			}
			return s.record(ctx, tx, "passkey.revoked", M{"person": c.ID, "site": site, "fingerprint": fp})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
}
