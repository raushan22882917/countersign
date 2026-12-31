package main

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// statusRoutes tells anyone whether each part works, and nothing else. Answers
// are shared for a few seconds, so many visitors cost no more than one.
func (s *Server) statusRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	var mu sync.Mutex
	var last M
	var at, pageAt time.Time
	var page bool
	c := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h("GET /v1/status", func(w http.ResponseWriter, r *http.Request) error {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(at) > 5*time.Second {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
			defer cancel()
			var executor bool
			err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executors WHERE NOT own AND last_seen_at > now() - interval '60 seconds')`).Scan(&executor)
			if time.Since(pageAt) > 30*time.Second {
				res, err := c.Get(s.cfg.Approver.Origin + "/healthz")
				if err == nil {
					res.Body.Close()
				}
				page, pageAt = err == nil && res.StatusCode == http.StatusOK, time.Now()
			}
			at = time.Now()
			last = M{"database": err == nil, "executor": executor, "approvals": page, "checked_at": at.UTC().Format(time.RFC3339)}
		}
		return send(w, 200, last)
	})
}
