package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"countersign/packages/core"
)

//go:embed schema.sql
var schema string

type Config struct {
	Dashboard, Approver core.Site
	StaticDir           string
	DecisionWindow      time.Duration
	ExecutionWindow     time.Duration
}

type Server struct {
	db      *pgxpool.Pool
	cfg     Config
	policy  *Policy
	org     string
	pushKey *ecdsa.PrivateKey

	mu     sync.Mutex
	wake   chan struct{} // closed and replaced whenever something changes
	seen   map[string]time.Time
	limits map[string]*bucket
}

type apiError struct {
	Status int
	Msg    string
}

func (e apiError) Error() string { return e.Msg }

func fail(status int, format string, a ...any) error {
	return apiError{status, fmt.Sprintf(format, a...)}
}

func NewServer(ctx context.Context, db *pgxpool.Pool, cfg Config, p *Policy) (*Server, error) {
	if err := applySchema(ctx, db); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	s := &Server{db: db, cfg: cfg, policy: p, wake: make(chan struct{}), seen: map[string]time.Time{}, limits: map[string]*bucket{}}
	if _, err := db.Exec(ctx, `INSERT INTO settings VALUES ('org', $1) ON CONFLICT DO NOTHING`, newID("org")); err != nil {
		return nil, err
	}
	if err := s.loadPushKey(ctx); err != nil {
		return nil, fmt.Errorf("push key: %w", err)
	}
	return s, db.QueryRow(ctx, `SELECT value FROM settings WHERE key='org'`).Scan(&s.org)
}

// applySchema runs schema.sql only when it differs from what the database has.
// Its statements take exclusive locks, and the command line tools start while
// the server is busy, so running it every time could deadlock.
func applySchema(ctx context.Context, db *pgxpool.Pool) error {
	want := hex.EncodeToString(hash(schema))
	current := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) (bool, error) {
		var exists bool
		if err := q.QueryRow(ctx, `SELECT to_regclass('settings') IS NOT NULL`).Scan(&exists); err != nil || !exists {
			return false, err
		}
		var have string
		err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='schema'`).Scan(&have)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return have == want, err
	}
	if ok, err := current(db); ok || err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7202)`); err != nil {
			return err
		}
		if ok, err := current(tx); ok || err != nil {
			return err // another process applied it while this one waited
		}
		if _, err := tx.Exec(ctx, schema); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO settings VALUES ('schema', $1) ON CONFLICT (key) DO UPDATE SET value=$1`, want)
		return err
	})
}

func (s *Server) changed() {
	s.mu.Lock()
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

func (s *Server) waiter() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

// longPoll runs try until it reports done, something fails, or the wait ends.
func (s *Server) longPoll(ctx context.Context, wait time.Duration, try func() (bool, error)) error {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		w := s.waiter()
		if done, err := try(); done || err != nil {
			return err
		}
		select {
		case <-w:
		case <-timeout.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

func (s *Server) tx(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, f)
}

func newID(prefix string) string {
	b := make([]byte, 10)
	rand.Read(b)
	return prefix + "_" + strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

func newToken(prefix string) (string, []byte) {
	b := make([]byte, 32)
	rand.Read(b)
	t := prefix + "_" + core.B64.EncodeToString(b)
	return t, hash(t)
}

func hash(t string) []byte { h := sha256.Sum256([]byte(t)); return h[:] }

// record adds one entry to the hash-chained evidence log inside the caller's
// transaction, so an action and its evidence are saved together or not at all.
func (s *Server) record(ctx context.Context, tx pgx.Tx, typ string, payload any) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7201)`); err != nil {
		return err
	}
	var seq int64
	var prev string
	err := tx.QueryRow(ctx, `SELECT seq, hash FROM evidence_log ORDER BY seq DESC LIMIT 1`).Scan(&seq, &prev)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	p, err := core.Canonical(payload)
	if err != nil {
		return err
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO evidence_log VALUES ($1,$2,$3,$4,$5,$6)`, seq+1, at, typ, string(p), prev, evidenceHash(seq+1, at, typ, string(p), prev))
	return err
}

func evidenceHash(seq int64, at, typ, payload, prev string) string {
	b, _ := core.Canonical([]any{seq, at, typ, payload, prev})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type M = map[string]any

func send(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func read(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fail(400, "The request body is not valid: %v", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return fail(400, "The request body has extra data.")
	}
	return nil
}

type bucket struct {
	n     int
	reset time.Time
}

// limit allows n calls a minute for each client address. Each route counts by itself,
// so an agent that keeps trying to renew its key cannot stop people signing in.
func (s *Server) limit(r *http.Request, n int) error {
	// The proxy in front replaces this header with the real client address.
	ip := r.Header.Get("X-Real-IP")
	if ip == "" {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	ip += " " + r.URL.Path
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if len(s.limits) > 10000 {
		clear(s.limits)
	}
	b := s.limits[ip]
	if b == nil || now.After(b.reset) {
		b = &bucket{0, now.Add(time.Minute)}
		s.limits[ip] = b
	}
	if b.n++; b.n > n {
		return fail(429, "Too many attempts. Wait a minute and try again.")
	}
	return nil
}

func (s *Server) Handler() (http.Handler, error) {
	mux := http.NewServeMux()
	h := func(pattern string, f func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			err := f(w, r)
			if err == nil || errors.Is(err, context.Canceled) && r.Context().Err() != nil {
				return // answered, or the client went away
			}
			var a apiError
			switch {
			case errors.As(err, &a):
			case errors.Is(err, pgx.ErrNoRows):
				a = apiError{404, "Not found."}
			default:
				slog.Error("request failed", "path", r.URL.Path, "err", err)
				a = apiError{500, "Something went wrong on the server."}
			}
			send(w, a.Status, M{"error": a.Msg})
		})
	}
	h("GET /healthz", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.db.Ping(r.Context()); err != nil {
			return err
		}
		return send(w, 200, M{"ok": true})
	})
	s.statusRoutes(h)
	s.authRoutes(h)
	s.requestRoutes(h)
	s.executorRoutes(h)
	s.adminRoutes(h)
	s.sessionRoutes(h)
	s.policyRoutes(h)
	s.reportRoutes(h)
	s.safetyRoutes(h)
	s.watchRoutes(h)
	s.guardRoutes(h)
	s.pushRoutes(h)
	h("/v1/", func(http.ResponseWriter, *http.Request) error { return fail(404, "Not found.") })
	if s.cfg.StaticDir != "" {
		static, err := staticSite(s.cfg.StaticDir)
		if err != nil {
			return nil, err
		}
		mux.Handle("/", static)
	}
	return s.cors(mux), nil
}

// Only the approval page may call this API from another origin, and it never
// sends cookies: it uses a bearer token held in the page's memory.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		if r.Header.Get("Origin") == s.cfg.Approver.Origin {
			w.Header().Set("Access-Control-Allow-Origin", s.cfg.Approver.Origin)
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(204)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
