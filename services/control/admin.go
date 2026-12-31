package main

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var groupName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

func (s *Server) addPerson(ctx context.Context, by, name, email string, groups []string, admin bool) (id, link string, err error) {
	name, email = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(email))
	if name == "" || len(name) > 100 || len(email) > 200 || !strings.Contains(email, "@") {
		return "", "", fail(422, "Enter a name and a valid email address.")
	}
	if groups == nil {
		groups = []string{}
	}
	for _, g := range groups {
		if !groupName.MatchString(g) {
			return "", "", fail(422, "Group names use lowercase letters, numbers and dashes.")
		}
	}
	id = newID("prn")
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO principals(id,kind,name,email,groups,is_admin) VALUES ($1,'person',$2,$3,$4,$5)`, id, name, email, groups, admin); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return fail(409, "Someone with this email already exists.")
			}
			return err
		}
		if link, err = s.newInvite(ctx, tx, id, "dashboard"); err != nil {
			return err
		}
		return s.record(ctx, tx, "person.added", M{"person": id, "by": by, "groups": groups, "admin": admin})
	})
	return id, link, err
}

func (s *Server) addAgent(ctx context.Context, by, owner, name string) (id, token string, err error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", "", fail(422, "Enter a name for the agent.")
	}
	id = newID("agp")
	token, th := newToken("agt")
	return id, token, s.tx(ctx, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM principals WHERE id=$1 AND kind='person' AND NOT disabled)`, owner).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fail(422, "Choose an active person to own this agent.")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO principals(id,kind,name,owner_id,token_hash) VALUES ($1,'agent',$2,$3,$4)`, id, name, owner, th); err != nil {
			return err
		}
		return s.record(ctx, tx, "agent.added", M{"agent": id, "owner": owner, "by": by})
	})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, key, q string, args ...any) error {
	rows, err := s.db.Query(r.Context(), q, args...)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return err
	}
	return send(w, 200, M{key: out})
}

func (s *Server) adminRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/principals", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return s.list(w, r, "principals", `SELECT p.id, p.kind, p.name, p.email, p.groups, p.is_admin, p.disabled, p.owner_id, o.name AS owner, p.created_at,
			(SELECT count(*) FROM authenticators a WHERE a.principal_id=p.id AND site='dashboard' AND revoked_at IS NULL) AS signin_keys,
			(SELECT count(*) FROM authenticators a WHERE a.principal_id=p.id AND site='approver' AND revoked_at IS NULL) AS approval_keys,
			EXISTS(SELECT 1 FROM lockdowns l WHERE l.principal_id=p.id AND l.lifted_at IS NULL) AS locked
			FROM principals p LEFT JOIN principals o ON o.id=p.owner_id ORDER BY p.kind DESC, p.created_at`)
	})
	h("POST /v1/people", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		var in struct {
			Name    string   `json:"name"`
			Email   string   `json:"email"`
			Groups  []string `json:"groups"`
			IsAdmin bool     `json:"is_admin"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		id, link, err := s.addPerson(r.Context(), c.ID, in.Name, in.Email, in.Groups, in.IsAdmin)
		if err != nil {
			return err
		}
		return send(w, 201, M{"id": id, "link": link})
	})
	h("POST /v1/agents", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		var in struct {
			Name  string `json:"name"`
			Owner string `json:"owner"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		id, token, err := s.addAgent(r.Context(), c.ID, in.Owner, in.Name)
		if err != nil {
			return err
		}
		return send(w, 201, M{"id": id, "token": token})
	})
	// Turns off sign-in, tokens and new decisions for someone who left.
	h("POST /v1/principals/{id}/disable", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		id, ctx := r.PathValue("id"), r.Context()
		if id == c.ID {
			return fail(409, "You cannot turn off your own access.")
		}
		err = s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `UPDATE principals SET disabled=true WHERE id=$1 AND NOT disabled`, id)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
			if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE principal_id=$1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE requests SET state='cancelled', detail='The requester was turned off', updated_at=now()
				WHERE (requester_id=$1 OR person_id=$1) AND state IN ('preparing','pending','approved')`, id); err != nil {
				return err
			}
			return s.record(ctx, tx, "principal.disabled", M{"principal": id, "by": c.ID})
		})
		if err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"ok": true})
	})
	h("POST /v1/principals/{id}/lockdown", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		var in struct {
			Reason string `json:"reason"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Reason = strings.TrimSpace(in.Reason); in.Reason == "" || len(in.Reason) > 500 {
			return fail(422, "Say why you are locking this account.")
		}
		ctx := r.Context()
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var id string
			if err := tx.QueryRow(ctx, `SELECT id FROM principals WHERE id=$1`, r.PathValue("id")).Scan(&id); err != nil {
				return err
			}
			return s.lockdown(ctx, tx, id, c.ID, in.Reason)
		}); err != nil {
			return err
		}
		s.changed()
		return send(w, 201, M{"ok": true})
	})
	h("GET /v1/lockdowns", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return s.list(w, r, "lockdowns", `SELECT l.id, l.principal_id, p.name, p.kind, l.reason, b.name AS started_by, l.started_at, l.lifted_at,
			(SELECT count(*) FROM lockdown_lifts x WHERE x.lockdown_id=l.id) AS lifts
			FROM lockdowns l JOIN principals p ON p.id=l.principal_id JOIN principals b ON b.id=l.started_by ORDER BY l.started_at DESC LIMIT 100`)
	})
	h("POST /v1/lockdowns/{id}/lift", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		ctx, id, n := r.Context(), r.PathValue("id"), 0
		err = s.tx(ctx, func(tx pgx.Tx) error {
			var principal, owner string
			if err := tx.QueryRow(ctx, `SELECT l.principal_id, COALESCE(p.owner_id,p.id) FROM lockdowns l JOIN principals p ON p.id=l.principal_id WHERE l.id=$1 AND l.lifted_at IS NULL FOR UPDATE OF l`, id).Scan(&principal, &owner); err != nil {
				return err
			}
			if owner == c.ID {
				return fail(403, "You cannot unlock yourself or an agent you own.")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO lockdown_lifts(lockdown_id,person_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, c.ID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM lockdown_lifts WHERE lockdown_id=$1`, id).Scan(&n); err != nil {
				return err
			}
			if n >= 2 {
				if _, err := tx.Exec(ctx, `UPDATE lockdowns SET lifted_at=now() WHERE id=$1`, id); err != nil {
					return err
				}
			}
			return s.record(ctx, tx, "lockdown.lift", M{"lockdown": id, "by": c.ID, "signatures": n})
		})
		if err != nil {
			return err
		}
		return send(w, 200, M{"signatures": n, "lifted": n >= 2})
	})
	h("GET /v1/policy", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return send(w, 200, M{"version": s.policy.Version, "text": s.policy.Text})
	})
	h("GET /v1/evidence", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		if r.URL.Query().Get("all") != "" {
			w.Header().Set("Content-Disposition", `attachment; filename="evidence-`+time.Now().UTC().Format("2006-01-02")+`.json"`)
			return s.list(w, r, "evidence", `SELECT * FROM evidence_log ORDER BY seq`)
		}
		return s.list(w, r, "evidence", `SELECT * FROM evidence_log ORDER BY seq DESC LIMIT 100`)
	})
	h("GET /v1/evidence/verify", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		n, bad, err := s.verifyEvidence(r.Context())
		if err != nil {
			return err
		}
		return send(w, 200, M{"entries": n, "first_broken": bad, "ok": bad == 0})
	})
}

func (s *Server) verifyEvidence(ctx context.Context) (n, bad int64, err error) {
	rows, err := s.db.Query(ctx, `SELECT seq, at, type, payload, previous_hash, hash FROM evidence_log ORDER BY seq`)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	prev := ""
	for rows.Next() {
		var seq int64
		var at, typ, payload, p, h string
		if err := rows.Scan(&seq, &at, &typ, &payload, &p, &h); err != nil {
			return n, 0, err
		}
		if n++; seq != n || p != prev || h != evidenceHash(seq, at, typ, payload, p) {
			return n, seq, nil
		}
		prev = h
	}
	return n, 0, rows.Err()
}
