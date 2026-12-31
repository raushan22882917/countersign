// Command control is the control server. It stores requests, policy and
// evidence. It holds no provider credential and cannot create an approval.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"countersign/packages/pages"

	"countersign/packages/core"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func site(origin string) (core.Site, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.Path != "" || u.Scheme != "https" && u.Hostname() != "localhost" {
		return core.Site{}, fmt.Errorf("%q must be an https address without a path", origin)
	}
	return core.Site{Origin: origin, RPID: u.Hostname()}, nil
}

func seconds(k, def string) time.Duration {
	d, err := time.ParseDuration(env(k, def))
	if err != nil || d < 10*time.Second || d > time.Hour {
		slog.Error("invalid duration", "name", k)
		os.Exit(1)
	}
	return d
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "health" {
		return pages.Healthy("http://127.0.0.1:8080/healthz")
	}
	var cfg Config
	var err error
	if cfg.Dashboard, err = site(env("DASHBOARD_ORIGIN", "http://localhost:8080")); err != nil {
		return err
	}
	if cfg.Approver, err = site(env("APPROVER_ORIGIN", "http://localhost:8081")); err != nil {
		return err
	}
	if cfg.Approver.Origin == cfg.Dashboard.Origin {
		return fmt.Errorf("the dashboard and the approval page need different addresses")
	}
	cfg.StaticDir = os.Getenv("STATIC_DIR")
	cfg.DecisionWindow, cfg.ExecutionWindow = seconds("DECISION_WINDOW", "5m"), seconds("EXECUTION_WINDOW", "5m")
	policy, err := LoadPolicy(env("POLICY_FILE", "policies/default.cedar"))
	if err != nil {
		return err
	}
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	s, err := NewServer(ctx, db, cfg, policy)
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	name, email := flags.String("name", "", "name"), flags.String("email", "", "email")
	groups, admin := flags.String("groups", "", "comma-separated groups"), flags.Bool("admin", false, "administrator")
	key, owner := flags.String("public-key", "", "executor public key"), flags.String("owner", "", "owner person ID")
	if len(os.Args) > 2 {
		flags.Parse(os.Args[2:])
	}
	switch cmd {
	case "serve":
		return s.serve(ctx)
	case "person-add":
		var g []string
		if *groups != "" {
			g = strings.Split(*groups, ",")
		}
		id, link, err := s.addPerson(ctx, "server-operator", *name, *email, g, *admin)
		if err == nil {
			fmt.Printf("person: %s\nlink (24 hours, one use): %s\n", id, link)
		}
		return err
	case "invite":
		var link string
		err := s.tx(ctx, func(tx pgx.Tx) (err error) {
			var id string
			if err := tx.QueryRow(ctx, `SELECT id FROM principals WHERE email=lower($1) AND NOT disabled`, *email).Scan(&id); err != nil {
				return err
			}
			if link, err = s.newInvite(ctx, tx, id, "dashboard"); err != nil {
				return err
			}
			return s.record(ctx, tx, "person.reinvited", M{"person": id, "by": "server-operator"})
		})
		if err == nil {
			fmt.Printf("link (24 hours, one use): %s\n", link)
		}
		return err
	case "agent-add":
		id, token, err := s.addAgent(ctx, "server-operator", *owner, *name)
		if err == nil {
			fmt.Printf("agent: %s\ntoken (shown once): %s\n", id, token)
		}
		return err
	case "executor-add":
		id, err := s.addExecutor(ctx, *name, *key)
		if err == nil {
			fmt.Printf("executor: %s\norg: %s\n", id, s.org)
		}
		return err
	case "evidence-verify":
		n, bad, err := s.verifyEvidence(ctx)
		if err == nil && bad != 0 {
			return fmt.Errorf("the evidence chain is broken at entry %d", bad)
		}
		if err == nil {
			fmt.Printf("%d entries, chain intact\n", n)
		}
		return err
	}
	return fmt.Errorf("unknown command %q", cmd)
}

func (s *Server) serve(ctx context.Context) error {
	h, err := s.Handler()
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: env("LISTEN", ":8080"), Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 90 * time.Second}
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				srv.Shutdown(c)
				return
			case <-t.C:
				if err := s.tick(ctx); err != nil && ctx.Err() == nil {
					slog.Error("deadline check failed", "err", err)
				}
			}
		}
	}()
	slog.Info("control server ready", "listen", srv.Addr, "policy", s.policy.Version)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}
