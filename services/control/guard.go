package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

// Limits narrow what one agent may ask for. They only ever take away: the policy
// and the approvals still apply to everything that is left.
type Limits struct {
	Accounts []string `json:"accounts"` // empty means every connected account
	Types    []string `json:"types"`    // empty means every operation
	PerDay   int      `json:"per_day"`  // 0 means no limit
	Money    float64  `json:"money"`    // refunds in 24 hours, in the payment's currency; 0 means no limit
}

func (l *Limits) allows(typ, account string) bool {
	return l == nil || (len(l.Accounts) == 0 || slices.Contains(l.Accounts, account)) && (len(l.Types) == 0 || slices.Contains(l.Types, typ))
}

// overLimit is a refusal that is worth writing down.
type overLimit struct{ why string }

func (e overLimit) Error() string { return e.why }

func (s *Server) limitsOf(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) (l *Limits, frozen bool, err error) {
	err = q.QueryRow(ctx, `SELECT limits, frozen_at IS NOT NULL FROM principals WHERE id=$1`, id).Scan(&l, &frozen)
	return
}

// guard runs inside the transaction that saves a request, after the lock on its owner.
func (s *Server) guard(ctx context.Context, tx pgx.Tx, c *Caller, typ, account string, params map[string]string) error {
	if c.Kind != "agent" {
		return nil
	}
	l, frozen, err := s.limitsOf(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if frozen {
		return fail(423, "This agent is frozen. An administrator can let it work again.")
	}
	if l == nil {
		return nil
	}
	if !l.allows(typ, account) {
		return overLimit{"This agent is not allowed to ask for that. Its limits are set in the dashboard."}
	}
	var n int
	var sum float64
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(sum((parameters->>'amount')::numeric) FILTER (WHERE type LIKE '%.refund' AND state NOT IN ('denied','expired','cancelled','failed')),0)::float8
		FROM requests WHERE requester_id=$1 AND created_at>now()-interval '24 hours'`, c.ID).Scan(&n, &sum); err != nil {
		return err
	}
	if l.PerDay > 0 && n >= l.PerDay {
		return overLimit{"This agent has used its " + strconv.Itoa(l.PerDay) + " requests for 24 hours."}
	}
	if l.Money > 0 && strings.HasSuffix(typ, ".refund") {
		amount, err := strconv.ParseFloat(params["amount"], 64)
		if err != nil || sum+amount > l.Money+1e-9 {
			return overLimit{"This would go over the agent's limit for refunds in 24 hours."}
		}
	}
	return nil
}

func (s *Server) noteOverLimit(ctx context.Context, c *Caller, op catalog.Operation, typ, account, why string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := s.openIncident(ctx, tx, Incident{Kind: "refused", Title: c.Name + " went past its limits", Severity: "medium", Principal: c.ID,
			Detail: op.Title + " in " + account + ". " + why + " Nothing ran. More tries are in the evidence."}); err != nil {
			return err
		}
		return s.record(ctx, tx, "agent.limited", M{"agent": c.ID, "type": typ, "account": account, "detail": why})
	})
}

// freeze stops agents at once. Unlike a lock, one administrator can end it.
func (s *Server) freeze(ctx context.Context, tx pgx.Tx, by, why string, ids []string) (int, error) {
	// The same lock a new request takes, so none slips in while this runs.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(h) FROM (SELECT DISTINCT hashtext(owner_id) AS h FROM principals WHERE id=ANY($1) ORDER BY 1) x`, ids); err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `UPDATE principals SET frozen_at=now() WHERE id=ANY($1) AND kind='agent' AND frozen_at IS NULL AND NOT disabled RETURNING id`, ids)
	if err != nil {
		return 0, err
	}
	done, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET state='cancelled', detail='The agent was frozen', updated_at=now() WHERE requester_id=ANY($1) AND state IN ('preparing','pending','approved')`, done); err != nil {
		return 0, err
	}
	for _, id := range done {
		p := M{"agent": id, "detail": why}
		if by != "" {
			p["by"] = by
		}
		if err := s.record(ctx, tx, "agent.frozen", p); err != nil {
			return 0, err
		}
	}
	return len(done), nil
}

// frozenBots is what one computer's gate must refuse now. "*" is everything.
func (s *Server) frozenBots(ctx context.Context, executor string) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT '*' WHERE EXISTS(SELECT 1 FROM stops WHERE lifted_at IS NULL) UNION ALL
		(SELECT name FROM gate_bots WHERE executor_id=$1 AND frozen_at IS NOT NULL ORDER BY name)`, executor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

var botName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func (s *Server) noteBots(ctx context.Context, tx pgx.Tx, executor string, bots []core.Bot) error {
	if len(bots) > 100 {
		return fail(422, "One computer can have 100 bots.")
	}
	names := []string{}
	for _, b := range bots {
		if !botName.MatchString(b.Name) || !botName.MatchString(b.System) || len(b.May) > 600 || len(b.LastAt) > 40 {
			return fail(422, "A bot is not valid.")
		}
		names = append(names, b.Name)
		if _, err := tx.Exec(ctx, `INSERT INTO gate_bots(executor_id,name,about) VALUES ($1,$2,$3) ON CONFLICT (executor_id,name) DO UPDATE SET about=$3, gone=false`, executor, b.Name, b); err != nil {
			return err
		}
	}
	// A bot that comes back under the same name is still frozen.
	_, err := tx.Exec(ctx, `UPDATE gate_bots SET gone=true WHERE executor_id=$1 AND name<>ALL($2) AND NOT gone`, executor, names)
	return err
}

func tokenHash(s string) ([]byte, bool) {
	b, err := hex.DecodeString(s)
	return b, err == nil && len(b) == 32
}

func (s *Server) guardRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /v1/agents", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.adminLook(r); err != nil {
			return err
		}
		days, err := s.setting(r.Context(), s.db, "agent_key_days")
		if err != nil {
			return err
		}
		n, _ := strconv.Atoi(days)
		return s.answer(w, r, M{"key_days": n}, map[string]string{
			"agents": `SELECT p.id, p.name, o.name AS owner, COALESCE(p.token_at,p.created_at) AS key_at, p.token_used_at AS used_at, p.renew_key IS NOT NULL AS renews, NOT token_live(p) AS renewing,
				p.frozen_at, p.limits, EXISTS(SELECT 1 FROM lockdowns l WHERE l.principal_id IN (p.id,o.id) AND l.lifted_at IS NULL) AS locked,
				(SELECT count(*) FROM agent_clients a WHERE a.principal_id=p.id) AS programs,
				(SELECT count(*) FROM requests r WHERE r.requester_id=p.id AND r.created_at>now()-interval '24 hours') AS asked
				FROM principals p JOIN principals o ON o.id=p.owner_id WHERE p.kind='agent' AND NOT p.disabled AND NOT o.disabled ORDER BY p.name`,
			"bots": `SELECT b.executor_id AS computer_id, e.name AS computer, COALESCE(e.last_seen_at>now()-interval '90 seconds', false) AS online, b.name, b.about, b.frozen_at
				FROM gate_bots b JOIN executors e ON e.id=b.executor_id WHERE NOT b.gone AND e.removed_at IS NULL ORDER BY b.name`,
			"accounts": `SELECT DISTINCT jsonb_object_keys(accounts) AS account FROM executors WHERE removed_at IS NULL ORDER BY 1`,
			"people":   `SELECT p.id, p.name, p.is_admin, p.groups, (SELECT max(greatest(x.created_at, x.last_seen_at)) FROM sessions x WHERE x.principal_id=p.id) AS seen_at FROM principals p WHERE kind='person' AND NOT disabled ORDER BY name`,
		})
	})
	h("GET /v1/agents/{id}/activity", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.admin(r); err != nil {
			return err
		}
		ctx, id := r.Context(), r.PathValue("id")
		events, err := s.rows(ctx, `SELECT * FROM evidence_log WHERE payload::jsonb->>'requester'=$1 OR payload::jsonb->>'agent'=$1 OR payload::jsonb->>'principal'=$1
			OR payload::jsonb->>'request' IN (SELECT id FROM requests WHERE requester_id=$1) ORDER BY seq DESC LIMIT 60`, id)
		if err != nil {
			return err
		}
		names, err := s.names(ctx)
		if err != nil {
			return err
		}
		return send(w, 200, M{"events": events, "names": names})
	})

	// A code sets up the agents of one computer, each with a token of its own.
	h("POST /v1/agent-codes", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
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
		if in.Name, err = short(in.Name, 40, "Enter a name for the computer."); err != nil {
			return err
		}
		ctx := r.Context()
		code, th := newToken("set")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `INSERT INTO agent_codes SELECT $1,$2,id,$4,now()+interval '1 hour' FROM principals WHERE id=$3 AND kind='person' AND NOT disabled`, th, in.Name, in.Owner, c.ID)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return fail(422, "Choose an active person to own these agents.")
			}
			return s.record(ctx, tx, "agent.code", M{"name": in.Name, "owner": in.Owner, "by": c.ID})
		}); err != nil {
			return err
		}
		return send(w, 201, M{"code": code})
	})
	// The computer makes the tokens itself and sends only their hashes.
	h("POST /v1/agent-codes/use", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 20); err != nil {
			return err
		}
		var in struct {
			Code   string `json:"code"`
			Agents []struct {
				Client    string `json:"client"`
				TokenHash string `json:"token_hash"`
				RenewKey  string `json:"renew_key"`
			} `json:"agents"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if len(in.Agents) == 0 || len(in.Agents) > 20 {
			return fail(422, "Set up between 1 and 20 agents.")
		}
		ctx, ids := r.Context(), M{}
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			var name, owner, by string
			err := tx.QueryRow(ctx, `UPDATE agent_codes c SET used_at=now() FROM principals o, principals b WHERE c.token_hash=$1 AND c.used_at IS NULL AND c.expires_at>now()
				AND o.id=c.owner_id AND NOT o.disabled AND b.id=c.created_by AND b.is_admin AND NOT b.disabled RETURNING c.name, c.owner_id, c.created_by`, hash(in.Code)).Scan(&name, &owner, &by)
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(400, "This code does not work. It works once, for an hour. Create a new one in the dashboard.")
			} else if err != nil {
				return err
			}
			for _, a := range in.Agents {
				title, ok := clientTitles[a.Client]
				th, good := tokenHash(a.TokenHash)
				pub, err := base64.StdEncoding.DecodeString(a.RenewKey)
				if !ok || !good || err != nil || len(pub) != ed25519.PublicKeySize || ids[a.Client] != nil {
					return fail(422, "An agent is not valid.")
				}
				id := newID("agp")
				if _, err := tx.Exec(ctx, `INSERT INTO principals(id,kind,name,owner_id,token_hash,token_at,renew_key) VALUES ($1,'agent',$2,$3,$4,now(),$5)`, id, title+" on "+name, owner, th, a.RenewKey); err != nil {
					return err
				}
				if err := s.record(ctx, tx, "agent.added", M{"agent": id, "owner": owner, "by": by}); err != nil {
					return err
				}
				ids[a.Client] = id
			}
			return nil
		}); err != nil {
			return err
		}
		return send(w, 201, M{"agents": ids})
	})

	// An agent swaps its own token once the old one has stopped. Only its private
	// renewal key can do that, so a token that leaked cannot renew itself.
	h("POST /v1/agent-key/renew", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.limit(r, 60); err != nil {
			return err
		}
		var in struct {
			Agent     string `json:"agent"`
			TokenHash string `json:"token_hash"`
			At        int64  `json:"at"`
			Signature string `json:"signature"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		deny := fail(401, "This key cannot be renewed. Set the agent up again with a new code from the dashboard.")
		th, ok := tokenHash(in.TokenHash)
		if d := time.Since(time.UnixMilli(in.At)); !ok || d > 5*time.Minute || d < -5*time.Minute {
			return deny
		}
		ctx, copied := r.Context(), false
		err := s.tx(ctx, func(tx pgx.Tx) error {
			var name, key string
			var last int64
			var live, same bool
			err := tx.QueryRow(ctx, `SELECT p.name, p.renew_key, p.renewed_ms, token_live(p), COALESCE(p.token_hash=$2,false) FROM principals p JOIN principals o ON o.id=p.owner_id
				WHERE p.id=$1 AND p.renew_key IS NOT NULL AND NOT p.disabled AND NOT o.disabled FOR UPDATE OF p`, in.Agent, th).Scan(&name, &key, &last, &live, &same)
			if errors.Is(err, pgx.ErrNoRows) {
				return deny
			} else if err != nil {
				return err
			}
			pub, _ := base64.StdEncoding.DecodeString(key)
			sig, _ := base64.StdEncoding.DecodeString(in.Signature)
			if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, core.RenewMessage(in.Agent, in.TokenHash, in.At), sig) {
				return deny
			}
			if live && same {
				return nil // the answer to an earlier try was lost
			}
			if in.At <= last {
				return deny
			}
			if live {
				// Its current token works, so whoever asks has the renewal key but not the token: a copy.
				copied = true
				if _, err := s.freeze(ctx, tx, "", "Two copies of its key are in use", []string{in.Agent}); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE principals SET renewed_ms=$2 WHERE id=$1`, in.Agent, in.At); err != nil {
					return err
				}
				if _, err := s.openIncident(ctx, tx, Incident{Kind: "copied", Title: "The key of " + name + " may have been copied", Severity: "high", Principal: in.Agent,
					Detail: "Two copies of its key tried to renew. The agent was frozen. If you did not restore an old backup or copy the folder yourself, turn this agent off and set it up again with a new code."}); err != nil {
					return err
				}
				return s.record(ctx, tx, "agent.key_copied", M{"agent": in.Agent})
			}
			if same {
				return deny // the old token cannot come back
			}
			if _, err := tx.Exec(ctx, `UPDATE principals SET token_hash=$2, token_at=now(), token_used_at=NULL, renewed_ms=$3 WHERE id=$1`, in.Agent, th, in.At); err != nil {
				return err
			}
			return s.record(ctx, tx, "agent.renewed", M{"agent": in.Agent})
		})
		if err != nil {
			return err
		}
		if copied {
			s.changed()
			return fail(409, "This agent was frozen, because two copies of its key are in use. Ask an administrator.")
		}
		return send(w, 200, M{"ok": true})
	})
	// One click: the old tokens stop at once, and each agent renews its own the next time it is used.
	h("POST /v1/agents/renew", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		ctx, done, skipped := r.Context(), 0, 0
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `UPDATE principals SET token_hash=NULL WHERE kind='agent' AND NOT disabled AND renew_key IS NOT NULL AND token_hash IS NOT NULL AND ($1='' OR id=$1) RETURNING id`, in.ID)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := s.record(ctx, tx, "agent.renew_asked", M{"agent": id, "by": c.ID}); err != nil {
					return err
				}
			}
			done = len(ids)
			return tx.QueryRow(ctx, `SELECT count(*) FROM principals WHERE kind='agent' AND NOT disabled AND renew_key IS NULL AND ($1='' OR id=$1)`, in.ID).Scan(&skipped)
		}); err != nil {
			return err
		}
		return send(w, 200, M{"renewed": done, "skipped": skipped})
	})
	h("POST /v1/agents/schedule", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in struct {
			Days int `json:"days"`
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if !slices.Contains([]int{0, 1, 7, 30, 90}, in.Days) {
			return fail(422, "Choose how often keys are renewed.")
		}
		ctx := r.Context()
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO settings VALUES ('agent_key_days',$1) ON CONFLICT (key) DO UPDATE SET value=$1`, strconv.Itoa(in.Days)); err != nil {
				return err
			}
			return s.record(ctx, tx, "settings.changed", M{"by": c.ID, "agent_key_days": in.Days})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
	// Stopping is quick; letting something work again needs a passkey.
	h("POST /v1/agents/freeze", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.admin(r)
		if err != nil {
			return err
		}
		var in struct {
			ID       string `json:"id"`       // one agent
			Computer string `json:"computer"` // or one bot on a computer
			Bot      string `json:"bot"`
			All      bool   `json:"all"` // or everything
			Off      bool   `json:"off"` // let it work again
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Off {
			if in.All {
				return fail(422, "Let agents work again one at a time.")
			}
			if err := s.fresh(r); err != nil {
				return err
			}
		}
		if !in.All && in.ID == "" && in.Bot == "" {
			return fail(422, "Choose what to freeze.")
		}
		ctx, n := r.Context(), 0
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			if in.All || in.ID != "" {
				ids := []string{in.ID}
				if in.All {
					rows, err := tx.Query(ctx, `SELECT id FROM principals WHERE kind='agent' AND NOT disabled`)
					if err != nil {
						return err
					}
					if ids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
						return err
					}
				}
				if in.Off {
					t, err := tx.Exec(ctx, `UPDATE principals SET frozen_at=NULL WHERE id=$1 AND kind='agent' AND frozen_at IS NOT NULL`, in.ID)
					if err != nil {
						return err
					}
					if n = int(t.RowsAffected()); n > 0 {
						if err := s.record(ctx, tx, "agent.unfrozen", M{"agent": in.ID, "by": c.ID}); err != nil {
							return err
						}
					}
				} else if n, err = s.freeze(ctx, tx, c.ID, "", ids); err != nil {
					return err
				}
			}
			if in.All || in.Bot != "" {
				rows, err := tx.Query(ctx, `UPDATE gate_bots SET frozen_at=CASE WHEN $4 THEN NULL ELSE now() END WHERE NOT gone AND ($1 OR executor_id=$2 AND name=$3) AND (frozen_at IS NOT NULL)=$4 RETURNING executor_id, name`, in.All, in.Computer, in.Bot, in.Off)
				if err != nil {
					return err
				}
				bots, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (b [2]string, err error) { return b, row.Scan(&b[0], &b[1]) })
				if err != nil {
					return err
				}
				typ := "bot.frozen"
				if in.Off {
					typ = "bot.unfrozen"
				}
				for _, b := range bots {
					if err := s.record(ctx, tx, typ, M{"executor": b[0], "name": b[1], "by": c.ID}); err != nil {
						return err
					}
				}
				n += len(bots)
			}
			if n == 0 && !in.All {
				return fail(409, "Nothing changed. It may already be done.")
			}
			return nil
		}); err != nil {
			return err
		}
		s.changed()
		return send(w, 200, M{"changed": n})
	})
	h("POST /v1/agents/{id}/limits", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.freshAdmin(r)
		if err != nil {
			return err
		}
		var in Limits
		if err := read(r, &in); err != nil {
			return err
		}
		if in.PerDay < 0 || in.PerDay > 10000 || !(in.Money >= 0 && in.Money <= 1e9) || len(in.Accounts) > 200 || len(in.Types) > len(catalog.All) {
			return fail(422, "A limit is not valid.")
		}
		for _, a := range in.Accounts {
			if !accountName.MatchString(a) {
				return fail(422, "An account name is not valid.")
			}
		}
		for _, t := range in.Types {
			if _, ok := catalog.All[t]; !ok {
				return fail(422, "Unknown operation.")
			}
		}
		ctx, id := r.Context(), r.PathValue("id")
		if err := s.tx(ctx, func(tx pgx.Tx) error {
			t, err := tx.Exec(ctx, `UPDATE principals SET limits=$2 WHERE id=$1 AND kind='agent' AND NOT disabled`, id, in)
			if err != nil {
				return err
			}
			if t.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
			return s.record(ctx, tx, "agent.limits", M{"agent": id, "by": c.ID, "accounts": in.Accounts, "types": in.Types, "per_day": in.PerDay, "money": strconv.FormatFloat(in.Money, 'f', -1, 64)})
		}); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
}

var clientTitles = map[string]string{"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor", "grok": "Grok", "copilot": "GitHub Copilot", "gemini": "Gemini CLI",
	"antigravity": "Antigravity", "devin": "Devin", "opencode": "OpenCode", "kiro": "Kiro", "cli": "Terminal"}
