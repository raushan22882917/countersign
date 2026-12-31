package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

const requestView = `SELECT r.id, r.type, r.account, r.parameters, r.justification, r.state, r.detail, r.envelope, r.digest, r.rule, r.policy_version,
	r.decide_by, r.execute_by, r.created_at, r.updated_at, r.person_id, p.name AS requester, p.kind AS requester_kind, o.name AS person,
	(SELECT count(*) FROM approvals a WHERE a.request_id=r.id AND a.verdict='approve') AS approvals,
	EXISTS(SELECT 1 FROM approvals a WHERE a.request_id=r.id AND a.person_id=$1) AS decided_by_me
	FROM requests r JOIN principals p ON p.id=r.requester_id JOIN principals o ON o.id=r.person_id `

func pageWait(r *http.Request) time.Duration {
	n, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	return time.Duration(min(max(n, 0), 25)) * time.Second
}

func (s *Server) canSee(c *Caller) string {
	// Requesters see their own; approvers and administrators see everything.
	if c.Kind == "person" && (c.IsAdmin || len(c.Groups) > 0) {
		return "true"
	}
	if c.Kind == "agent" {
		return "r.requester_id=$1"
	}
	return "r.person_id=$1"
}

func (s *Server) locked(ctx context.Context, tx pgx.Tx, ids ...string) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM lockdowns WHERE lifted_at IS NULL AND principal_id=ANY($1)`, ids).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fail(423, "This account is locked. Two administrators must unlock it.")
	}
	return nil
}

func (s *Server) requestRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/catalog", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.caller(r)
		if err != nil {
			return err
		}
		rows, err := s.db.Query(r.Context(), `SELECT id, name, own, slack, accounts, trusted_keys, trust_hash, version, last_seen_at, COALESCE(last_seen_at>now()-interval '90 seconds', false) AS online FROM executors WHERE removed_at IS NULL ORDER BY own DESC, name`)
		if err != nil {
			return err
		}
		ex, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		if c.Kind == "agent" {
			l, _, err := s.limitsOf(r.Context(), s.db, c.ID)
			if err != nil {
				return err
			}
			for _, e := range ex { // an agent is shown only what it may ask for
				left := M{}
				accounts, _ := e["accounts"].(map[string]any)
				for a, types := range accounts {
					list, _ := types.([]any)
					if list = slices.DeleteFunc(list, func(t any) bool { return !l.allows(t.(string), a) }); len(list) > 0 {
						left[a] = list
					}
				}
				e["accounts"] = left
			}
		}
		out := M{"operations": catalog.All, "executors": ex}
		if c.Kind == "person" {
			rows, err := s.db.Query(r.Context(), `SELECT a.client, max(a.last_seen_at) AS last_seen_at FROM agent_clients a JOIN principals p ON p.id=a.principal_id WHERE NOT p.disabled GROUP BY a.client`)
			if err != nil {
				return err
			}
			if out["agents"], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
				return err
			}
			var approvers int
			if err := s.db.QueryRow(r.Context(), `SELECT count(DISTINCT a.principal_id) FROM authenticators a JOIN principals p ON p.id=a.principal_id WHERE a.site='approver' AND a.revoked_at IS NULL AND NOT p.disabled`).Scan(&approvers); err != nil {
				return err
			}
			out["approvers"] = approvers
		}
		return send(w, 200, out)
	})

	h("POST /v1/intents", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.caller(r)
		if err != nil {
			return err
		}
		if c.Site == "approver" {
			return fail(403, "Requests cannot be made from the approval page.")
		}
		var in struct {
			Type          string            `json:"type"`
			Account       string            `json:"account"`
			Parameters    map[string]string `json:"parameters"`
			Justification string            `json:"justification"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		op, err := catalog.Validate(in.Type, in.Parameters)
		if err != nil {
			return fail(422, "Not a valid operation: %v.", err)
		}
		in.Justification = strings.TrimSpace(in.Justification)
		if in.Justification == "" || utf8.RuneCountInString(in.Justification) > 500 {
			return fail(422, "Give a reason of up to 500 characters.")
		}
		rule, ok := s.policy.Evaluate(c, in.Type, in.Account, op, in.Parameters)
		ctx := r.Context()
		if !ok {
			if err := s.tx(ctx, func(tx pgx.Tx) error {
				if _, err := s.openIncident(ctx, tx, Incident{Kind: "refused", Title: c.Name + " asked for something your policy blocks", Severity: "medium", Principal: c.ID,
					Detail: op.Title + " in " + in.Account + ". It was refused and nothing ran. More tries are in the evidence."}); err != nil {
					return err
				}
				return s.record(ctx, tx, "intent.refused", M{"requester": c.ID, "type": in.Type, "account": in.Account, "parameters": in.Parameters, "policy": s.policy.Version})
			}); err != nil {
				return err
			}
			return send(w, 403, M{"decision": "deny", "error": "Blocked by policy. This operation cannot be requested."})
		}
		id := newID("req")
		err = s.tx(ctx, func(tx pgx.Tx) error {
			// One advisory lock per person keeps the limit below exact.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, c.PersonID); err != nil {
				return err
			}
			if err := s.stopped(ctx, tx); err != nil {
				return err
			}
			if err := s.locked(ctx, tx, c.ID, c.PersonID); err != nil {
				return err
			}
			if err := s.paused(ctx, tx, c.ID); err != nil {
				return err
			}
			if err := s.guard(ctx, tx, c, in.Type, in.Account, in.Parameters); err != nil {
				return err
			}
			var open int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM requests WHERE person_id=$1 AND state IN ('preparing','pending')`, c.PersonID).Scan(&open); err != nil {
				return err
			}
			if open >= 10 {
				return fail(429, "You already have 10 requests waiting. Wait for a decision or cancel one.")
			}
			var ex string
			err := tx.QueryRow(ctx, `SELECT id FROM executors WHERE removed_at IS NULL AND last_seen_at>now()-interval '90 seconds' AND accounts->$1 ? $2 ORDER BY id LIMIT 1`, in.Account, in.Type).Scan(&ex)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(409, "No connected executor can do this in %q.", in.Account)
			} else if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO requests(id,requester_id,person_id,executor_id,type,account,parameters,justification,rule,policy_version,state)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'preparing')`, id, c.ID, c.PersonID, ex, in.Type, in.Account, in.Parameters, in.Justification, rule, s.policy.Version); err != nil {
				return err
			}
			return s.record(ctx, tx, "request.created", M{"request": id, "requester": c.ID, "type": in.Type, "account": in.Account, "parameters": in.Parameters, "policy": s.policy.Version})
		})
		if o := (overLimit{}); errors.As(err, &o) {
			if err := s.noteOverLimit(ctx, c, op, in.Type, in.Account, o.why); err != nil {
				return err
			}
			return fail(403, "%s", o.why)
		}
		if err != nil {
			return err
		}
		s.changed()
		return send(w, 202, M{"decision": "needs_approval", "request_id": id, "approvals_required": rule.Approvals, "url": s.cfg.Dashboard.Origin + "/request/?id=" + id})
	})

	h("GET /v1/requests", s.listRequests)

	h("GET /v1/requests/{id}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.caller(r)
		if err != nil {
			return err
		}
		var out M
		known, approvals := r.URL.Query().Get("state"), r.URL.Query().Get("approvals")
		err = s.longPoll(r.Context(), pageWait(r), func() (bool, error) {
			rows, err := s.db.Query(r.Context(), requestView+`WHERE r.id=$2 AND ($1::text IS NOT NULL) AND `+s.canSee(c), c.ID, r.PathValue("id"))
			if err != nil {
				return false, err
			}
			out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToMap)
			return err == nil && (out["state"] != known || approvals != "" && approvals != fmt.Sprint(out["approvals"])), err
		})
		if err != nil {
			return err
		}
		if out == nil {
			return nil // the client went away
		}
		rows, err := s.db.Query(r.Context(), `SELECT a.person_id, p.name, a.verdict, a.created_at FROM approvals a JOIN principals p ON p.id=a.person_id WHERE request_id=$1 ORDER BY a.created_at`, r.PathValue("id"))
		if err != nil {
			return err
		}
		if out["decisions"], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
			return err
		}
		rows, err = s.db.Query(r.Context(), `SELECT at, type, COALESCE(payload::jsonb->>'verdict','') AS verdict, COALESCE(payload::jsonb->>'person','') AS person_id FROM evidence_log WHERE payload::jsonb->>'request'=$1 ORDER BY seq`, r.PathValue("id"))
		if err != nil {
			return err
		}
		if out["timeline"], err = pgx.CollectRows(rows, pgx.RowToMap); err != nil {
			return err
		}
		var receipt, sig *string
		err = s.db.QueryRow(r.Context(), `SELECT receipt, signature FROM executions WHERE request_id=$1`, r.PathValue("id")).Scan(&receipt, &sig)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out["receipt"], out["receipt_signature"], out["now"] = receipt, sig, time.Now()
		return send(w, 200, out)
	})

	h("POST /v1/requests/{id}/cancel", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.caller(r)
		if err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		err = s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `UPDATE requests SET state='cancelled', updated_at=now() WHERE id=$1 AND (requester_id=$2 OR person_id=$2) AND state IN ('preparing','pending','approved')`, id, c.ID)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return fail(409, "This request can no longer be cancelled.")
			}
			return s.record(ctx, tx, "request.cancelled", M{"request": id, "by": c.ID})
		})
		if err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"ok": true})
	})

	h("POST /v1/requests/{id}/decisions", s.decide)
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) error {
	c, err := s.person(r)
	if err != nil {
		return err
	}
	if c.Site != "approver" {
		return fail(403, "Decisions are made on the approval page.")
	}
	var in struct {
		Verdict   string         `json:"verdict"`
		Assertion core.Assertion `json:"assertion"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if !slices.Contains([]string{core.VerdictApprove, core.VerdictDeny, core.VerdictReport}, in.Verdict) {
		return fail(400, "Unknown decision.")
	}
	ctx, id := r.Context(), r.PathValue("id")
	state := ""
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var envelope, digest, requester string
		var decideBy time.Time
		err := tx.QueryRow(ctx, `SELECT state, COALESCE(envelope,''), COALESCE(digest,''), COALESCE(decide_by,now()), requester_id FROM requests WHERE id=$1 FOR UPDATE`, id).
			Scan(&state, &envelope, &digest, &decideBy, &requester)
		if err != nil {
			return err
		}
		if state != "pending" || !time.Now().Before(decideBy) {
			return fail(409, "This request is no longer waiting for a decision.")
		}
		e, d, err := core.OpenEnvelope([]byte(envelope))
		if err != nil || d != digest {
			return errors.New("stored envelope does not match its digest")
		}
		if e.Requester.Person == c.ID {
			return fail(403, "You cannot decide on your own request, or one made by an agent you own.")
		}
		if !slices.ContainsFunc(c.Groups, func(g string) bool { return slices.Contains(e.Groups, g) }) {
			return fail(403, "You are not in a group that can decide this.")
		}
		var key string
		err = tx.QueryRow(ctx, `SELECT public_key FROM authenticators WHERE credential_id=$1 AND principal_id=$2 AND site='approver' AND revoked_at IS NULL`, in.Assertion.CredentialID, c.ID).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return fail(403, "This passkey is not registered for approvals.")
		} else if err != nil {
			return err
		}
		if err := core.CheckAssertion(key, in.Assertion, in.Verdict, digest, s.cfg.Approver); err != nil {
			return fail(403, "The signature was not accepted: %v.", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO approvals(request_id,person_id,verdict,assertion) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, c.ID, in.Verdict, in.Assertion); err != nil {
			return err
		}
		if err := s.record(ctx, tx, "request.decision", M{"request": id, "person": c.ID, "verdict": in.Verdict, "digest": digest, "assertion": in.Assertion}); err != nil {
			return err
		}
		if in.Verdict != core.VerdictApprove {
			state = "denied"
			if _, err := tx.Exec(ctx, `UPDATE requests SET state='denied', detail=$2, updated_at=now() WHERE id=$1`, id, "Denied by "+c.Name); err != nil {
				return err
			}
			if in.Verdict == core.VerdictReport {
				// The report names whoever raised it: the agent if there was one.
				return s.lockdown(ctx, tx, requester, c.ID, "Reported as suspicious from request "+id, id)
			}
			return nil
		}
		var n int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM approvals WHERE request_id=$1 AND verdict='approve'`, id).Scan(&n); err != nil {
			return err
		}
		if n >= e.Approvals {
			state = "approved"
			if _, err := tx.Exec(ctx, `UPDATE requests SET state='approved', updated_at=now() WHERE id=$1`, id); err != nil {
				return err
			}
			by, _ := time.Parse(time.RFC3339, e.ExecuteBy)
			_, err = tx.Exec(ctx, `INSERT INTO permits(id,request_id,executor_id,expires_at) VALUES ($1,$2,$3,$4)`, newID("prm"), id, e.Executor, by)
		}
		return err
	})
	if err != nil {
		return err
	}
	s.changed()
	return send(w, 200, M{"state": state})
}

func (s *Server) lockdown(ctx context.Context, tx pgx.Tx, principal, by, reason, request string) error {
	added, err := tx.Exec(ctx, `INSERT INTO lockdowns(id,principal_id,reason,started_by) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, newID("lck"), principal, reason, by)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE principal_id=$1`, principal); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET state='cancelled', detail='Stopped by a lockdown', updated_at=now()
		WHERE (requester_id=$1 OR person_id=$1) AND state IN ('preparing','pending','approved')`, principal); err != nil {
		return err
	}
	if err := s.record(ctx, tx, "lockdown.started", M{"principal": principal, "by": by, "reason": reason}); err != nil || added.RowsAffected() == 0 {
		return err
	}
	var name string
	if err := tx.QueryRow(ctx, `SELECT name FROM principals WHERE id=$1`, principal).Scan(&name); err != nil {
		return err
	}
	i := Incident{Kind: "locked", Title: name + " was locked", Detail: reason, Severity: "medium", Principal: principal, By: by}
	if request != "" {
		i.Kind, i.Title, i.Severity, i.Request, i.Detail = "reported", name+" was reported for a suspicious request", "high", request, "An approver denied the request and reported it. The account was locked."
	}
	_, err = s.openIncident(ctx, tx, i)
	return err
}

// seal builds the exact envelope once the executor has read the target.
func (s *Server) seal(ctx context.Context, tx pgx.Tx, id, executor string, facts map[string]string) error {
	var e core.Envelope
	var rule Rule
	var params []byte
	var requester, kind, name string
	err := tx.QueryRow(ctx, `SELECT r.type, r.account, r.parameters, r.justification, r.policy_version, r.rule, o.id, o.name, p.id, p.kind, p.name
		FROM requests r JOIN principals p ON p.id=r.requester_id JOIN principals o ON o.id=r.person_id
		WHERE r.id=$1 AND r.executor_id=$2 AND r.state='preparing' FOR UPDATE OF r`, id, executor).
		Scan(&e.Type, &e.Account, &params, &e.Justification, &e.PolicyVersion, &rule, &e.Requester.Person, &e.Requester.PersonName, &requester, &kind, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(409, "This request is not waiting for an inspection.")
	} else if err != nil {
		return err
	}
	if err := json.NewDecoder(bytes.NewReader(params)).Decode(&e.Parameters); err != nil {
		return err
	}
	if kind == "agent" {
		e.Requester.Agent, e.Requester.AgentName = requester, name
	}
	now := time.Now().UTC().Truncate(time.Second)
	decide := now.Add(s.cfg.DecisionWindow)
	execute := decide.Add(s.cfg.ExecutionWindow)
	e.V, e.Org, e.Executor, e.TypeVersion, e.Target = core.EnvelopeVersion, s.org, executor, catalog.All[e.Type].Version, facts
	e.Approvals, e.Groups, e.Nonce = rule.Approvals, rule.Groups, rand.Text()
	e.CreatedAt, e.DecideBy, e.ExecuteBy = core.Stamp(now), core.Stamp(decide), core.Stamp(execute)
	raw, digest, err := e.Seal()
	if err != nil {
		return err
	}
	if _, _, err := core.OpenEnvelope(raw); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET state='pending', envelope=$2, digest=$3, decide_by=$4, execute_by=$5, updated_at=now() WHERE id=$1`, id, string(raw), digest, decide, execute); err != nil {
		return err
	}
	return s.record(ctx, tx, "request.sealed", M{"request": id, "digest": digest, "envelope": string(raw)})
}

const undecided = "Nobody decided in time"

// tick applies deadlines. A timeout only denies, unless the company also chose
// to pause whoever asked.
func (s *Server) tick(ctx context.Context) error {
	n := 0
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE requests SET updated_at=now(),
			state=CASE state WHEN 'preparing' THEN 'failed' WHEN 'executing' THEN 'unknown' ELSE 'expired' END,
			detail=CASE state WHEN 'preparing' THEN 'The executor did not read the target in time'
				WHEN 'pending' THEN '`+undecided+`'
				WHEN 'approved' THEN 'The executor did not start in time'
				ELSE 'No result was received. Check the provider before trying again' END
			WHERE (state='preparing' AND created_at<now()-interval '60 seconds') OR (state='pending' AND decide_by<=now())
			   OR (state='approved' AND execute_by<=now()) OR (state='executing' AND updated_at<now()-interval '15 minutes')
			RETURNING id, state, detail, requester_id, type`)
		if err != nil {
			return err
		}
		done, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		n = len(done)
		for _, d := range done {
			if err := s.record(ctx, tx, "request."+d["state"].(string), M{"request": d["id"], "detail": d["detail"]}); err != nil {
				return err
			}
			id, requester := d["id"].(string), d["requester_id"].(string)
			switch {
			case d["state"] == "unknown":
				if _, err := s.openIncident(ctx, tx, Incident{Kind: "unknown", Title: "No result came back: " + catalog.All[d["type"].(string)].Title, Severity: "high", Principal: requester, Request: id,
					Detail: "The operation was started, but nobody knows if it finished. Check the system itself before trying again."}); err != nil {
					return err
				}
			case d["detail"] == undecided:
				if err := s.pause(ctx, tx, id, requester); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM auth_nonces WHERE expires_at<now()`)
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE NOT (`+liveSession+`)`)
		}
		return err
	})
	if err == nil && n > 0 {
		s.changed()
	}
	return err
}

// notify tells approvers something is waiting. It links to the approval page and
// cannot approve anything. It carries no text written by the requester.
func (s *Server) notify(id string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.pushRequest(ctx, id); err != nil {
			slog.Warn("push notifications failed", "err", err)
		}
	}()
}
