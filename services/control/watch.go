package main

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

// watches says who may see the security view: administrators, and people in the
// group "security", who can look and write notes but change nothing else.
func (c *Caller) watches() bool {
	return c.Kind == "person" && c.Site == "dashboard" && (c.IsAdmin || slices.Contains(c.Groups, "security"))
}

// looker may read what is being tracked, and nothing more: whoever watches on the
// dashboard, and an administrator on the approval app. That app holds a sign-in
// of one hour in memory, so it never gets a route that changes anything.
func (s *Server) looker(r *http.Request) (*Caller, error) {
	c, err := s.caller(r)
	if err == nil && !c.watches() && !c.adminPhone() {
		return nil, fail(403, "Only an administrator or someone in the security group can do this.")
	}
	return c, err
}

// adminLook is looker without the security group.
func (s *Server) adminLook(r *http.Request) (*Caller, error) {
	c, err := s.looker(r)
	if err == nil && !c.IsAdmin {
		return nil, fail(403, "Only an administrator can do this.")
	}
	return c, err
}

func (c *Caller) adminPhone() bool { return c.Kind == "person" && c.IsAdmin && c.Site == "approver" }

func (s *Server) watcher(r *http.Request) (*Caller, error) {
	c, err := s.caller(r)
	if err == nil && !c.watches() {
		return nil, fail(403, "Only an administrator or someone in the security group can do this.")
	}
	return c, err
}

var systemName = regexp.MustCompile(`^[A-Za-z0-9 ._()/-]{0,60}$`)

// noteHealth keeps a computer's latest answers, and opens an incident when a protection went off.
func (s *Server) noteHealth(ctx context.Context, tx pgx.Tx, id string, now *core.Health) error {
	if now != nil {
		if !systemName.MatchString(now.System) {
			return fail(422, "The system name is not valid.")
		}
		for _, c := range now.Checks() {
			if !slices.Contains([]string{"on", "off", "unknown"}, c[1]) {
				return fail(422, "A check is not valid.")
			}
		}
	}
	var name string
	var was *core.Health
	if err := tx.QueryRow(ctx, `SELECT name, health FROM executors WHERE id=$1`, id).Scan(&name, &was); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE executors SET health=$2 WHERE id=$1`, id, now); err != nil {
		return err
	}
	if (was == nil) != (now == nil) {
		if err := s.record(ctx, tx, "executor.health", M{"executor": id, "on": now != nil}); err != nil {
			return err
		}
	}
	if was == nil || now == nil {
		return nil
	}
	for i, c := range now.Checks() {
		if c[1] == "off" && was.Checks()[i][1] == "on" {
			if _, err := s.openIncident(ctx, tx, Incident{Kind: "health", Title: c[0] + " was turned off on " + name, Severity: "medium",
				Detail: "The computer reported this itself. Ask whoever uses it if they did it."}); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteAccounts remembers when each connection first appeared. Names only.
func (s *Server) noteAccounts(ctx context.Context, tx pgx.Tx, id string, accounts map[string][]string) error {
	names := []string{}
	for a := range accounts {
		names = append(names, a)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM executor_accounts WHERE executor_id=$1 AND account<>ALL($2)`, id, names); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO executor_accounts(executor_id,account) SELECT $1, unnest($2::text[]) ON CONFLICT DO NOTHING`, id, names)
	return err
}

func (s *Server) rows(ctx context.Context, q string, args ...any) ([]map[string]any, error) {
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToMap)
}

// answer runs several lists and sends them together.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, out M, lists map[string]string) error {
	for key, q := range lists {
		list, err := s.rows(r.Context(), q)
		if err != nil {
			return err
		}
		out[key] = list
	}
	return send(w, 200, out)
}

func (s *Server) watchRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/watch", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.looker(r); err != nil {
			return err
		}
		ctx := r.Context()
		counts, err := s.rows(ctx, `SELECT
			(SELECT count(*) FROM requests WHERE state='pending') AS waiting,
			(SELECT count(*) FROM requests WHERE state IN ('approved','executing')) AS running,
			(SELECT count(*) FROM evidence_log WHERE type='intent.refused' AND at::timestamptz>now()-interval '7 days') AS refused,
			(SELECT count(*) FROM requests WHERE state='denied' AND updated_at>now()-interval '7 days') AS denied,
			(SELECT count(DISTINCT principal_id) FROM sessions WHERE `+liveSession+`) AS signed_in,
			(SELECT count(*) FROM principals p WHERE is_admin AND NOT disabled AND EXISTS(SELECT 1 FROM authenticators a WHERE a.principal_id=p.id AND a.site='dashboard' AND a.revoked_at IS NULL)) AS admins,
			(SELECT count(*) FROM principals p WHERE kind='person' AND NOT disabled AND EXISTS(SELECT 1 FROM authenticators a WHERE a.principal_id=p.id AND a.site='approver' AND a.revoked_at IS NULL)) AS approvers`)
		if err != nil {
			return err
		}
		events, err := s.rows(ctx, `SELECT * FROM evidence_log WHERE type LIKE ANY($1) ORDER BY seq DESC LIMIT 10`, append([]string{"executor.%"}, evidenceKinds["safety"]...))
		if err != nil {
			return err
		}
		names, err := s.names(ctx)
		if err != nil {
			return err
		}
		return s.answer(w, r, M{"counts": counts[0], "events": events, "names": names, "latest": core.KeysVersion}, map[string]string{
			"stop":      `SELECT reason, started_at FROM stops WHERE lifted_at IS NULL`,
			"incidents": incidentView + `WHERE i.state<>'resolved' ORDER BY array_position(ARRAY['high','medium','low'], i.severity), i.opened_at DESC LIMIT 6`,
			"held": `SELECT p.id, p.name, p.kind, l.reason, l.started_at AS since, NULL::timestamptz AS until FROM lockdowns l JOIN principals p ON p.id=l.principal_id WHERE l.lifted_at IS NULL
				UNION ALL SELECT id, name, kind, 'A request ran out of time', NULL, paused_until FROM principals WHERE paused_until>now()
				UNION ALL SELECT id, name, kind, 'Frozen', frozen_at, NULL FROM principals WHERE frozen_at IS NOT NULL AND NOT disabled ORDER BY name`,
			"computers": `SELECT id, name, version, health, last_seen_at, COALESCE(last_seen_at>now()-interval '90 seconds', false) AS online, trusted_keys,
				(SELECT count(*) FROM executor_accounts a WHERE a.executor_id=e.id) AS connections FROM executors e WHERE own AND removed_at IS NULL ORDER BY name`,
		})
	})

	// Every key this server knows of, by name. It holds none that opens another system.
	h("GET /v1/keys", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return s.answer(w, r, M{}, map[string]string{
			"systems": `SELECT a.account, a.since, e.id AS computer_id, e.name AS computer, COALESCE(e.last_seen_at>now()-interval '90 seconds', false) AS online
				FROM executor_accounts a JOIN executors e ON e.id=a.executor_id WHERE e.own AND e.removed_at IS NULL ORDER BY a.account, e.name`,
			"tokens": `SELECT p.id, p.name, o.name AS owner, COALESCE(p.token_at, p.created_at) AS created_at, p.token_used_at AS used_at FROM principals p JOIN principals o ON o.id=p.owner_id
				WHERE p.kind='agent' AND NOT p.disabled AND NOT o.disabled ORDER BY p.name`,
			"passkeys": `SELECT a.fingerprint, a.site, a.created_at, p.id, p.name FROM authenticators a JOIN principals p ON p.id=a.principal_id WHERE a.revoked_at IS NULL AND NOT p.disabled ORDER BY p.name, a.site, a.created_at`,
			"links": `SELECT encode(i.token_hash,'hex') AS id, p.name, i.site AS kind, i.expires_at FROM invites i JOIN principals p ON p.id=i.principal_id WHERE i.used_at IS NULL AND i.expires_at>now()
				UNION ALL SELECT encode(token_hash,'hex'), name, 'computer', expires_at FROM executor_invites WHERE used_at IS NULL AND expires_at>now()
				UNION ALL SELECT encode(token_hash,'hex'), name, 'agents', expires_at FROM agent_codes WHERE used_at IS NULL AND expires_at>now() ORDER BY expires_at`,
		})
	})
	h("POST /v1/links/{id}/cancel", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var name string
			err := tx.QueryRow(ctx, `WITH a AS (UPDATE invites i SET expires_at=now() FROM principals p WHERE p.id=i.principal_id AND encode(i.token_hash,'hex')=$1 AND i.used_at IS NULL AND i.expires_at>now() RETURNING p.name),
				b AS (UPDATE executor_invites SET expires_at=now() WHERE encode(token_hash,'hex')=$1 AND used_at IS NULL AND expires_at>now() RETURNING name),
				c AS (UPDATE agent_codes SET expires_at=now() WHERE encode(token_hash,'hex')=$1 AND used_at IS NULL AND expires_at>now() RETURNING name) SELECT name FROM a UNION ALL SELECT name FROM b UNION ALL SELECT name FROM c`, r.PathValue("id")).Scan(&name)
			if err != nil {
				return err
			}
			return s.record(ctx, tx, "invite.cancelled", M{"name": name, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
	// The old token stops at once, so a leaked one is worth nothing.
	h("POST /v1/agents/{id}/token", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		token, th := newToken("agt")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `UPDATE principals SET token_hash=$2, token_at=now(), token_used_at=NULL, renew_key=NULL WHERE id=$1 AND kind='agent' AND NOT disabled`, id, th)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
			return s.record(ctx, tx, "agent.token_replaced", M{"agent": id, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 201, M{"token": token})
	})

	h("GET /v1/subscriptions", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return s.answer(w, r, M{}, map[string]string{
			"subscriptions": `SELECT s.id, s.name, s.provider, s.plan, s.price::float8 AS price, s.currency, s.months, to_char(next_renewal(s.renews_on, s.months),'YYYY-MM-DD') AS renews_on,
				next_renewal(s.renews_on, s.months)-current_date AS days, s.owner_id, p.name AS owner, p.disabled AS owner_gone FROM subscriptions s JOIN principals p ON p.id=s.owner_id WHERE s.removed_at IS NULL ORDER BY 8, s.name`,
			"people": `SELECT id, name FROM principals WHERE kind='person' AND NOT disabled ORDER BY name`,
		})
	})
	save := func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		var in struct {
			Name     string  `json:"name"`
			Provider string  `json:"provider"`
			Plan     string  `json:"plan"`
			Price    float64 `json:"price"`
			Currency string  `json:"currency"`
			Months   int     `json:"months"`
			RenewsOn string  `json:"renews_on"`
			Owner    string  `json:"owner"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Name, err = short(in.Name, 60, "Enter what it is called."); err != nil {
			return err
		}
		if in.Plan = strings.TrimSpace(in.Plan); utf8.RuneCountInString(in.Plan) > 60 {
			return fail(422, "Use up to 60 characters for the plan.")
		}
		if in.Provider != "" && (in.Provider == "sandbox" || len(typesOf(in.Provider)) == 0) {
			return fail(422, "Unknown system.")
		}
		if math.IsNaN(in.Price) || in.Price < 0 || in.Price > 1e8 {
			return fail(422, "Enter a price of 0 or more.")
		}
		if !slices.Contains(currencies, in.Currency) {
			return fail(422, "Choose a currency.")
		}
		if in.Months != 1 && in.Months != 12 {
			return fail(422, "Choose monthly or yearly.")
		}
		if on, err := time.Parse(time.DateOnly, in.RenewsOn); err != nil || on.Year() < 2000 || on.Year() > 2100 {
			return fail(422, "Enter the date it renews.")
		}
		ctx, id, event := r.Context(), r.PathValue("id"), "subscription.changed"
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM principals WHERE id=$1 AND kind='person' AND NOT disabled)`, in.Owner).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fail(422, "Choose an active person who is responsible.")
			}
			if id == "" {
				id, event = newID("sub"), "subscription.added"
				if _, err := tx.Exec(ctx, `INSERT INTO subscriptions(id,name,provider,plan,price,currency,months,renews_on,owner_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::text::date,$9)`,
					id, in.Name, in.Provider, in.Plan, in.Price, in.Currency, in.Months, in.RenewsOn, in.Owner); err != nil {
					return err
				}
			} else if t, err := tx.Exec(ctx, `UPDATE subscriptions SET name=$2,provider=$3,plan=$4,price=$5,currency=$6,months=$7,renews_on=$8::text::date,owner_id=$9 WHERE id=$1 AND removed_at IS NULL`,
				id, in.Name, in.Provider, in.Plan, in.Price, in.Currency, in.Months, in.RenewsOn, in.Owner); err != nil {
				return err
			} else if t.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
			return s.record(ctx, tx, event, M{"subscription": id, "name": in.Name, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"id": id})
	}
	h("POST /v1/subscriptions", save)
	h("POST /v1/subscriptions/{id}", save)
	h("POST /v1/subscriptions/{id}/remove", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var name string
			if err := tx.QueryRow(ctx, `UPDATE subscriptions SET removed_at=now() WHERE id=$1 AND removed_at IS NULL RETURNING name`, id).Scan(&name); err != nil {
				return err
			}
			return s.record(ctx, tx, "subscription.removed", M{"subscription": id, "name": name, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
}

var currencies = []string{"INR", "USD", "EUR", "GBP", "AED", "AUD", "CAD", "JPY", "SGD"}

func (s *Server) names(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name FROM principals UNION ALL SELECT id, name FROM executors`)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	var id, name string
	if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return names, err
}

// typesOf lists the operations of one system.
func typesOf(provider string) []string {
	out := []string{}
	for t, op := range catalog.All {
		if op.Provider == provider {
			out = append(out, t)
		}
	}
	return out
}
