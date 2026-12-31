package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type Incident struct{ Kind, Title, Detail, Severity, Principal, Request, By string }

// openIncident records that something needs a look. Someone who keeps asking for
// refused operations, or a request already listed, does not open a second one.
func (s *Server) openIncident(ctx context.Context, tx pgx.Tx, i Incident) (string, error) {
	if i.Kind == "refused" || i.Kind == "unknown" || i.Kind == "timeout" {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM incidents WHERE kind=$1 AND state<>'resolved' AND principal_id=NULLIF($2,'')
			AND ($1<>'unknown' OR request_id=NULLIF($3,''))`, i.Kind, i.Principal, i.Request).Scan(&n); err != nil || n > 0 {
			return "", err
		}
	}
	id := newID("inc")
	if _, err := tx.Exec(ctx, `INSERT INTO incidents(id,kind,title,detail,severity,principal_id,request_id,opened_by) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),NULLIF($8,''))`,
		id, i.Kind, i.Title, i.Detail, i.Severity, i.Principal, i.Request, i.By); err != nil {
		return "", err
	}
	p := M{"incident": id, "kind": i.Kind, "title": i.Title}
	if i.By != "" {
		p["by"] = i.By
	}
	if i.Request != "" {
		p["request"] = i.Request
	}
	return id, s.record(ctx, tx, "incident.opened", p)
}

// stopped refuses everything while an emergency stop is on.
func (s *Server) stopped(ctx context.Context, tx pgx.Tx) error {
	// Held until this transaction ends, so a stop waits for it and then cancels what it made.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(7410)`); err != nil {
		return err
	}
	var on bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stops WHERE lifted_at IS NULL)`).Scan(&on); err != nil {
		return err
	}
	if on {
		return fail(423, "An emergency stop is on. Nothing can be requested or run until an administrator ends it.")
	}
	return nil
}

// currentStop is what everyone who is signed in may know about the emergency stop.
func (s *Server) currentStop(ctx context.Context) (M, error) {
	var reason, by string
	var at time.Time
	var lifts, need int
	err := s.db.QueryRow(ctx, `SELECT s.reason, p.name, s.started_at, (SELECT count(*) FROM stop_lifts l WHERE l.stop_id=s.id), `+liftsNeeded+`
		FROM stops s JOIN principals p ON p.id=s.started_by WHERE s.lifted_at IS NULL`).Scan(&reason, &by, &at, &lifts, &need)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return M{"reason": reason, "by": by, "at": at, "lifts": lifts, "need": need}, err
}

// Two administrators end a stop, or one if there is only one who can sign in.
// Ending it approves nothing: every operation still needs its own approvals.
const liftsNeeded = `(SELECT greatest(1, least(2, count(*))) FROM principals a WHERE a.is_admin AND NOT a.disabled
	AND EXISTS(SELECT 1 FROM authenticators k WHERE k.principal_id=a.id AND k.site='dashboard' AND k.revoked_at IS NULL)
	AND NOT EXISTS(SELECT 1 FROM lockdowns l WHERE l.principal_id=a.id AND l.lifted_at IS NULL))`

func (s *Server) setting(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, key string) (v string, err error) {
	err = q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return v, err
}

// pause holds back whoever let a request run out, if the company chose that.
// Administrators can still sign in, so nobody can lock the company out this way.
func (s *Server) pause(ctx context.Context, tx pgx.Tx, request, requester string) error {
	v, err := s.setting(ctx, tx, "timeout_pause")
	minutes, _ := strconv.Atoi(v)
	if err != nil || minutes == 0 {
		return err
	}
	var name string
	var admin bool
	if err := tx.QueryRow(ctx, `UPDATE principals SET paused_until=now()+make_interval(mins=>$2) WHERE id=$1 RETURNING name, is_admin`, requester, minutes).Scan(&name, &admin); err != nil {
		return err
	}
	if !admin {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE principal_id=$1 AND site='dashboard'`, requester); err != nil {
			return err
		}
	}
	if err := s.record(ctx, tx, "principal.paused", M{"principal": requester, "request": request, "minutes": minutes}); err != nil {
		return err
	}
	_, err = s.openIncident(ctx, tx, Incident{Kind: "timeout", Title: name + " was paused after a request ran out of time", Severity: "low", Principal: requester, Request: request,
		Detail: "Nobody decided in time, and your settings pause whoever asked for " + strconv.Itoa(minutes) + " minutes."})
	return err
}

func (s *Server) paused(ctx context.Context, tx pgx.Tx, id string) error {
	var until *time.Time
	if err := tx.QueryRow(ctx, `SELECT paused_until FROM principals WHERE id=$1 AND paused_until>now()`, id).Scan(&until); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	return fail(423, "Paused for %d more minutes, because the last request ran out of time.", int(time.Until(*until).Minutes())+1)
}

func short(s string, n int, what string) (string, error) {
	if s = strings.TrimSpace(s); s == "" || utf8.RuneCountInString(s) > n {
		return "", fail(422, "%s Use up to %d characters.", what, n)
	}
	return s, nil
}

const incidentView = `SELECT i.id, i.kind, i.title, i.detail, i.severity, i.state, i.principal_id, p.name AS principal, p.kind AS principal_kind, i.request_id, o.name AS opened_by, i.opened_at, i.updated_at
		FROM incidents i LEFT JOIN principals p ON p.id=i.principal_id LEFT JOIN principals o ON o.id=i.opened_by `

func (s *Server) safetyRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/incidents", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.watcher(r); err != nil {
			return err
		}
		states := []string{"open", "investigating"}
		if r.URL.Query().Get("state") == "resolved" {
			states = []string{"resolved"}
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) > 200 {
			return fail(400, "Search for something shorter.")
		}
		return s.list(w, r, "incidents", incidentView+`WHERE i.state=ANY($1) AND (i.title ILIKE $2 OR i.detail ILIKE $2 OR p.name ILIKE $2 OR i.id ILIKE $2) ORDER BY i.opened_at DESC LIMIT 200`, states, contains(q))
	})
	h("GET /v1/incidents/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.watcher(r); err != nil {
			return err
		}
		rows, err := s.db.Query(r.Context(), incidentView+`WHERE i.id=$1`, r.PathValue("id"))
		if err != nil {
			return err
		}
		out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		rows, err = s.db.Query(r.Context(), `SELECT n.id, p.name AS person, n.state, n.note, n.created_at FROM incident_notes n JOIN principals p ON p.id=n.person_id WHERE n.incident_id=$1 ORDER BY n.id`, r.PathValue("id"))
		if err != nil {
			return err
		}
		if out["notes"], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
			return err
		}
		return send(w, 200, out)
	})
	h("POST /v1/incidents", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.watcher(r)
		if err != nil {
			return err
		}
		var in struct {
			Title    string `json:"title"`
			Detail   string `json:"detail"`
			Severity string `json:"severity"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Title, err = short(in.Title, 120, "Say in a few words what happened."); err != nil {
			return err
		}
		if in.Detail = strings.TrimSpace(in.Detail); utf8.RuneCountInString(in.Detail) > 2000 {
			return fail(422, "Use up to 2000 characters for the details.")
		}
		if !slices.Contains([]string{"low", "medium", "high"}, in.Severity) {
			return fail(422, "Choose how serious it is.")
		}
		var id string
		if err := s.tx(r.Context(), func(tx pgx.Tx) (err error) {
			id, err = s.openIncident(r.Context(), tx, Incident{Kind: "manual", Title: in.Title, Detail: in.Detail, Severity: in.Severity, By: c.ID})
			return err
		}); err != nil {
			return err
		}
		return send(w, 201, M{"id": id})
	})
	h("POST /v1/incidents/{id}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.watcher(r)
		if err != nil {
			return err
		}
		var in struct {
			State string `json:"state"`
			Note  string `json:"note"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		in.Note = strings.TrimSpace(in.Note)
		if !slices.Contains([]string{"open", "investigating", "resolved"}, in.State) {
			return fail(422, "Unknown status.")
		}
		if utf8.RuneCountInString(in.Note) > 2000 {
			return fail(422, "Use up to 2000 characters.")
		}
		ctx, id := r.Context(), r.PathValue("id")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var was string
			if err := tx.QueryRow(ctx, `SELECT state FROM incidents WHERE id=$1 FOR UPDATE`, id).Scan(&was); err != nil {
				return err
			}
			if in.Note == "" && (in.State == "resolved" || in.State == was) {
				return fail(422, "Write what you found or did.")
			}
			if _, err := tx.Exec(ctx, `UPDATE incidents SET state=$2, updated_at=now() WHERE id=$1`, id, in.State); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO incident_notes(incident_id,person_id,state,note) VALUES ($1,$2,$3,$4)`, id, c.ID, in.State, in.Note); err != nil {
				return err
			}
			return s.record(ctx, tx, "incident.updated", M{"incident": id, "by": c.ID, "state": in.State, "note": in.Note})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	// Starting a stop needs no fresh passkey, because it can only make things safer.
	h("POST /v1/stop", func(w http.ResponseWriter, r *http.Request) error {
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
		if in.Reason, err = short(in.Reason, 500, "Say why you are stopping everything."); err != nil {
			return err
		}
		ctx := r.Context()
		var n int64
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7410)`); err != nil {
				return err
			}
			id := newID("stp")
			t, err := tx.Exec(ctx, `INSERT INTO stops(id,reason,started_by) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, in.Reason, c.ID)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return fail(409, "An emergency stop is already on.")
			}
			if t, err = tx.Exec(ctx, `UPDATE requests SET state='cancelled', detail='Stopped by an emergency stop', updated_at=now() WHERE state IN ('preparing','pending','approved')`); err != nil {
				return err
			}
			n = t.RowsAffected()
			if err := s.record(ctx, tx, "stop.started", M{"stop": id, "by": c.ID, "reason": in.Reason, "cancelled": n}); err != nil {
				return err
			}
			_, err = s.openIncident(ctx, tx, Incident{Kind: "stopped", Title: "Emergency stop", Detail: in.Reason, Severity: "high", By: c.ID})
			return err
		}); err != nil {
			return err
		}
		s.changed()
		return send(w, 201, M{"cancelled": n})
	})
	h("POST /v1/stop/lift", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		ctx, n, need := r.Context(), 0, 0
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var id string
			err := tx.QueryRow(ctx, `SELECT id FROM stops WHERE lifted_at IS NULL FOR UPDATE`).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(409, "No emergency stop is on.")
			} else if err != nil {
				return err
			}
			if err := s.locked(ctx, tx, c.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO stop_lifts VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, c.ID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*), `+liftsNeeded+` FROM stop_lifts WHERE stop_id=$1`, id).Scan(&n, &need); err != nil {
				return err
			}
			if n >= need {
				if _, err := tx.Exec(ctx, `UPDATE stops SET lifted_at=now() WHERE id=$1`, id); err != nil {
					return err
				}
			}
			return s.record(ctx, tx, "stop.lift", M{"stop": id, "by": c.ID, "signatures": n, "needed": need})
		}); err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"signatures": n, "needed": need, "lifted": n >= need})
	})

	// What this person should know about, newest first. Built from the records themselves.
	h("GET /v1/notices", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		var seen time.Time
		if err := s.db.QueryRow(ctx, `SELECT COALESCE(notices_seen_at, created_at) FROM principals WHERE id=$1`, c.ID).Scan(&seen); err != nil {
			return err
		}
		rows, err := s.db.Query(ctx, `SELECT *, at>$4 AS unread FROM (
			SELECT 'decide' AS kind, r.id, r.created_at AS at, r.type AS title, r.state, r.parameters FROM requests r
				WHERE r.state='pending' AND r.person_id<>$1 AND $2::text[] && ARRAY(SELECT jsonb_array_elements_text(r.rule->'groups')) AND NOT EXISTS(SELECT 1 FROM approvals a WHERE a.request_id=r.id AND a.person_id=$1)
			UNION ALL SELECT 'ended', r.id, r.updated_at, r.type, r.state, r.parameters FROM requests r WHERE r.person_id=$1 AND r.state IN ('succeeded','failed','unknown','denied','expired')
			UNION ALL SELECT 'incident', i.id, i.opened_at, i.title, i.state, NULL FROM incidents i WHERE $3 AND i.kind<>'stopped' AND i.opened_by IS DISTINCT FROM $1
			UNION ALL SELECT 'renewal', b.id, greatest((next_renewal(b.renews_on, b.months)-14)::timestamptz, b.created_at), b.name, to_char(next_renewal(b.renews_on, b.months),'YYYY-MM-DD'), NULL FROM subscriptions b
				WHERE $5 AND b.removed_at IS NULL AND next_renewal(b.renews_on, b.months)-14<=current_date
			UNION ALL SELECT 'stop', s.id, s.started_at, s.reason, 'on', NULL FROM stops s
			UNION ALL SELECT 'stop', s.id, s.lifted_at, s.reason, 'off', NULL FROM stops s WHERE s.lifted_at IS NOT NULL
		) x WHERE at>now()-interval '30 days' ORDER BY at DESC LIMIT 50`, c.ID, c.Groups, c.watches(), seen, c.IsAdmin)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		return send(w, 200, M{"notices": list, "now": time.Now()})
	})
	h("POST /v1/notices/seen", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.onDashboard(r)
		if err != nil {
			return err
		}
		var in struct {
			At time.Time `json:"at"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if _, err := s.db.Exec(r.Context(), `UPDATE principals SET notices_seen_at=greatest(notices_seen_at, least($2, now())) WHERE id=$1`, c.ID, in.At); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	h("GET /v1/settings", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		company, err := s.setting(r.Context(), s.db, "company")
		if err != nil {
			return err
		}
		pause, err := s.setting(r.Context(), s.db, "timeout_pause")
		if err != nil {
			return err
		}
		minutes, _ := strconv.Atoi(pause)
		return send(w, 200, M{"company": company, "timeout_pause": minutes, "decision_seconds": s.cfg.DecisionWindow.Seconds(), "execution_seconds": s.cfg.ExecutionWindow.Seconds(), "policy_version": s.policy.Version})
	})
	h("POST /v1/settings", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in struct {
			Company string `json:"company"`
			Pause   int    `json:"timeout_pause"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Company = strings.TrimSpace(in.Company); utf8.RuneCountInString(in.Company) > 60 {
			return fail(422, "Use up to 60 characters for the name.")
		}
		if !slices.Contains([]int{0, 15, 60}, in.Pause) {
			return fail(422, "Choose how long to pause.")
		}
		ctx := r.Context()
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			for k, v := range map[string]string{"company": in.Company, "timeout_pause": strconv.Itoa(in.Pause)} {
				if _, err := tx.Exec(ctx, `INSERT INTO settings VALUES ($1,$2) ON CONFLICT (key) DO UPDATE SET value=$2`, k, v); err != nil {
					return err
				}
			}
			return s.record(ctx, tx, "settings.changed", M{"by": c.ID, "company": in.Company, "timeout_pause": in.Pause})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})

	h("GET /v1/principals/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		rows, err := s.db.Query(ctx, principalView+` WHERE p.id=$1`, id)
		if err != nil {
			return err
		}
		out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		for key, q := range map[string]string{
			"agents":    `SELECT id, name, disabled FROM principals WHERE owner_id=$1 ORDER BY created_at`,
			"clients":   `SELECT client, last_seen_at FROM agent_clients WHERE principal_id=$1 ORDER BY last_seen_at DESC`,
			"incidents": incidentView + `WHERE i.principal_id=$1 ORDER BY i.opened_at DESC LIMIT 10`,
			"counts":    `SELECT state, count(*) AS n FROM requests WHERE (requester_id=$1 OR person_id=$1) AND created_at>now()-interval '30 days' GROUP BY 1`,
		} {
			rows, err := s.db.Query(ctx, q, id)
			if err != nil {
				return err
			}
			if out[key], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
				return err
			}
		}
		return send(w, 200, out)
	})
	// Groups say who is asked to approve. The computer that holds the keys keeps
	// its own list, so this alone never makes someone's approval count.
	h("POST /v1/principals/{id}/groups", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in struct {
			Groups []string `json:"groups"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		groups := []string{}
		for _, g := range in.Groups {
			if !groupName.MatchString(g) {
				return fail(422, "Group names use lowercase letters, numbers and dashes.")
			}
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		if len(groups) > 20 {
			return fail(422, "Use up to 20 groups.")
		}
		ctx, id := r.Context(), r.PathValue("id")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var was []string
			if err := tx.QueryRow(ctx, `SELECT groups FROM principals WHERE id=$1 AND kind='person' AND NOT disabled FOR UPDATE`, id).Scan(&was); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE principals SET groups=$2 WHERE id=$1`, id, groups); err != nil {
				return err
			}
			return s.record(ctx, tx, "principal.groups", M{"principal": id, "by": c.ID, "from": was, "to": groups})
		}); err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"ok": true})
	})
	h("POST /v1/principals/{id}/resume", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `UPDATE principals SET paused_until=NULL WHERE id=$1 AND paused_until>now()`, id)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return fail(409, "This account is not paused.")
			}
			return s.record(ctx, tx, "principal.resumed", M{"principal": id, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
}
