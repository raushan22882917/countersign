package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"countersign/packages/catalog"
)

var openStates = []string{"preparing", "pending", "approved", "executing"}
var allStates = append(slices.Clone(openStates), "succeeded", "failed", "unknown", "denied", "expired", "cancelled")

// contains makes a pattern that matches the text itself, not wildcards in it.
func contains(q string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
}

// listRequests returns the newest first. "before" is the last id already shown.
func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) error {
	c, err := s.caller(r)
	if err != nil {
		return err
	}
	p := r.URL.Query()
	args := []any{c.ID}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	q := requestView + `WHERE ($1::text IS NOT NULL) AND ` + s.canSee(c)
	switch state := p.Get("state"); {
	case state == "":
	case state == "open":
		q += ` AND r.state=ANY(` + arg(openStates) + `)`
	case state == "stopped":
		q += ` AND r.state=ANY(` + arg([]string{"failed", "unknown", "denied", "expired", "cancelled"}) + `)`
	case slices.Contains(allStates, state):
		q += ` AND r.state=` + arg(state)
	default:
		return fail(400, "Unknown status.")
	}
	if text := strings.TrimSpace(p.Get("q")); text != "" {
		if len(text) > 200 {
			return fail(400, "Search for something shorter.")
		}
		types := []string{}
		for t, op := range catalog.All {
			if strings.Contains(strings.ToLower(op.Title), strings.ToLower(text)) {
				types = append(types, t)
			}
		}
		like := arg(contains(text))
		q += ` AND (r.type=ANY(` + arg(types) + `) OR r.id ILIKE ` + like + ` OR r.type ILIKE ` + like + ` OR r.account ILIKE ` + like + ` OR p.name ILIKE ` + like +
			` OR r.justification ILIKE ` + like + ` OR EXISTS(SELECT 1 FROM jsonb_each_text(r.parameters) x WHERE x.value ILIKE ` + like + `))`
	}
	if who := p.Get("who"); who != "" {
		a := arg(who)
		q += ` AND (r.requester_id=` + a + ` OR r.person_id=` + a + `)`
	}
	if system := p.Get("system"); system != "" {
		q += ` AND r.type=ANY(` + arg(typesOf(system)) + `)`
	}
	if before := p.Get("before"); before != "" {
		q += ` AND (r.created_at, r.id) < (SELECT created_at, id FROM requests WHERE id=` + arg(before) + `)`
	}
	n, _ := strconv.Atoi(p.Get("limit"))
	if n < 1 || n > 100 {
		n = 100
	}
	rows, err := s.db.Query(r.Context(), q+` ORDER BY r.created_at DESC, r.id DESC LIMIT `+arg(n+1), args...)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return err
	}
	more := len(out) > n
	if more {
		out = out[:n]
	}
	stop, err := s.currentStop(r.Context())
	if err != nil {
		return err
	}
	return send(w, 200, M{"requests": out, "more": more, "now": time.Now(), "stop": stop})
}

// able counts the people who could approve something asked for by this person.
func (s *Server) able(ctx context.Context, groups []string, requester string) (n int, err error) {
	return n, s.db.QueryRow(ctx, `SELECT count(*) FROM principals p WHERE p.kind='person' AND NOT p.disabled AND p.id<>$2 AND p.groups && $1
		AND EXISTS(SELECT 1 FROM authenticators a WHERE a.principal_id=p.id AND a.site='approver' AND a.revoked_at IS NULL)`, groups, requester).Scan(&n)
}

func (s *Server) policyRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/policy", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		return send(w, 200, M{"version": s.policy.Version, "text": s.policy.Text, "rules": s.policy.Rules})
	})
	// Says what the policy would do. It asks for nothing and runs nothing.
	h("POST /v1/policy/check", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		var in struct {
			Type       string            `json:"type"`
			Account    string            `json:"account"`
			Parameters map[string]string `json:"parameters"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		op, err := catalog.Validate(in.Type, in.Parameters)
		if err != nil {
			return fail(422, "Not a valid operation: %v.", err)
		}
		rule, ok := s.policy.Evaluate(c, in.Type, in.Account, op, in.Parameters)
		if !ok {
			return send(w, 200, M{"allowed": false})
		}
		n, err := s.able(r.Context(), rule.Groups, c.ID)
		if err != nil {
			return err
		}
		return send(w, 200, M{"allowed": true, "rule": rule, "able": n})
	})
}

// evidenceKinds groups event types the way the dashboard filters them.
var evidenceKinds = map[string][]string{
	"requests": {"request.%", "intent.%", "permit.%", "execution.%"},
	"access":   {"person.%", "agent.%", "bot.%", "principal.%", "lockdown.%", "passkey.%", "executor.%", "invite.%"},
	"signins":  {"session.%"},
	"safety":   {"incident.%", "stop.%", "lockdown.%", "settings.%", "principal.paused", "principal.resumed", "intent.refused", "agent.frozen", "agent.unfrozen", "agent.limited", "agent.key_copied", "bot.%"},
}

func (s *Server) reportRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/overview", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		see := `($1::text IS NOT NULL) AND ` + s.canSee(c)
		// Minutes east of UTC, so a day is the reader's own day.
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		offset = min(max(offset, -14*60), 14*60)
		span, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if !slices.Contains([]int{7, 30}, span) {
			span = 14
		}
		out := M{"now": time.Now()}
		rows, err := s.db.Query(ctx, `SELECT to_char(r.created_at AT TIME ZONE 'UTC' + make_interval(mins=>$2), 'YYYY-MM-DD') AS day,
			count(*) FILTER (WHERE r.state='succeeded') AS done, count(*) FILTER (WHERE r.state IN ('failed','unknown','denied','expired','cancelled')) AS stopped, count(*) AS total
			FROM requests r WHERE `+see+` AND r.created_at>now()-make_interval(days=>$3+1) GROUP BY 1 ORDER BY 1`, c.ID, offset, span)
		if err != nil {
			return err
		}
		if out["days"], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
			return err
		}
		rows, err = s.db.Query(ctx, `SELECT r.state, count(*) AS n FROM requests r WHERE `+see+` AND r.created_at>now()-make_interval(days=>$2) GROUP BY 1`, c.ID, span)
		if err != nil {
			return err
		}
		states := map[string]int{}
		var state string
		var n int
		if _, err = pgx.ForEachRow(rows, []any{&state, &n}, func() error { states[state] = n; return nil }); err != nil {
			return err
		}
		out["states"] = states
		var median *float64
		if err := s.db.QueryRow(ctx, `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM a.first-r.created_at))::float8 FROM requests r
			JOIN (SELECT request_id, min(created_at) AS first FROM approvals GROUP BY 1) a ON a.request_id=r.id WHERE `+see+` AND r.created_at>now()-make_interval(days=>$2)`, c.ID, span).Scan(&median); err != nil {
			return err
		}
		out["median_seconds"] = median
		if c.IsAdmin {
			var agents, locked, sessions, incidents int
			var entries int64
			if err := s.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM principals WHERE kind='agent' AND NOT disabled), (SELECT count(*) FROM lockdowns WHERE lifted_at IS NULL),
				(SELECT count(*) FROM sessions WHERE `+liveSession+`), (SELECT COALESCE(max(seq),0) FROM evidence_log), (SELECT count(*) FROM incidents WHERE state<>'resolved')`).Scan(&agents, &locked, &sessions, &entries, &incidents); err != nil {
				return err
			}
			out["admin"] = M{"agents": agents, "locked": locked, "sessions": sessions, "evidence": entries, "incidents": incidents}
		}
		return send(w, 200, out)
	})

	h("GET /v1/evidence", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.adminLook(r)
		if err != nil {
			return err
		}
		p := r.URL.Query()
		if p.Get("all") != "" {
			if c.adminPhone() {
				return fail(403, "Download the full history from the dashboard.")
			}
			w.Header().Set("Content-Disposition", `attachment; filename="evidence-`+time.Now().UTC().Format("2006-01-02")+`.json"`)
			return s.list(w, r, "evidence", `SELECT * FROM evidence_log ORDER BY seq`)
		}
		before, err := strconv.ParseInt(p.Get("before"), 10, 64)
		if err != nil || before < 1 {
			before = 1 << 62
		}
		kinds, ok := evidenceKinds[p.Get("kind")]
		if !ok {
			kinds = []string{"%"}
		}
		text := strings.TrimSpace(p.Get("q"))
		if len(text) > 200 {
			return fail(400, "Search for something shorter.")
		}
		rows, err := s.db.Query(r.Context(), `SELECT * FROM evidence_log WHERE seq<$1 AND type LIKE ANY($2) AND (type ILIKE $3 OR payload ILIKE $3
			OR EXISTS(SELECT 1 FROM principals p WHERE p.name ILIKE $3 AND position(p.id IN payload)>0)) ORDER BY seq DESC LIMIT 51`, before, kinds, contains(text))
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		more := len(list) > 50
		if more {
			list = list[:50]
		}
		// Names are looked up now; the entries themselves hold only ids.
		names, err := s.names(r.Context())
		if err != nil {
			return err
		}
		return send(w, 200, M{"evidence": list, "more": more, "names": names})
	})
}
