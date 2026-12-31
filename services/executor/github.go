package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

type GitHub struct {
	*client
	repos []string // the only repositories this account may touch
}

func newGitHub(base, tokenFile string, repos []string) *GitHub {
	return &GitHub{newClient("GitHub", base, tokenFile, map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}), repos}
}

func (g *GitHub) listed(p map[string]string) error {
	name := p["owner"] + "/" + p["repo"]
	if !slices.ContainsFunc(g.repos, func(r string) bool { return strings.EqualFold(r, name) }) {
		return fmt.Errorf("repository %s is not connected to this account", name)
	}
	return nil
}

// Check proves the key can read every listed repository.
func (g *GitHub) Check(ctx context.Context) error {
	for _, r := range g.repos {
		if _, err := g.call(ctx, "GET", "/repos/"+r, nil, nil); err != nil {
			return fmt.Errorf("%s: %w", r, err)
		}
	}
	return nil
}

func repoPath(p map[string]string) string {
	return "/repos/" + url.PathEscape(p["owner"]) + "/" + url.PathEscape(p["repo"])
}

func (g *GitHub) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if err := g.listed(p); err != nil {
		return nil, err
	}
	var repo struct {
		ID         int64  `json:"id"`
		FullName   string `json:"full_name"`
		Visibility string `json:"visibility"`
		Private    bool   `json:"private"`
		Branch     string `json:"default_branch"`
		Pushed     string `json:"pushed_at"`
		Archived   bool   `json:"archived"`
	}
	if _, err := g.call(ctx, "GET", repoPath(p), nil, &repo); err != nil {
		return nil, fmt.Errorf("repository: %w", err)
	}
	// The numeric ID changes if the name is reused for a different repository.
	f := map[string]string{"Repository": repo.FullName, "Repository ID": fmt.Sprint(repo.ID), "Visibility": repo.Visibility}
	switch op {
	case "github.repository.delete", "github.repository.make_public":
		if op == "github.repository.make_public" && !repo.Private {
			return nil, errors.New("the repository is already public")
		}
		f["Main branch"], f["Last push"], f["Archived"] = none(repo.Branch), none(repo.Pushed), map[bool]string{true: "yes", false: "no"}[repo.Archived]
	case "github.branch_protection.remove":
		var b struct {
			Reviews *struct {
				Count int `json:"required_approving_review_count"`
			} `json:"required_pull_request_reviews"`
			Checks *struct {
				Contexts []string `json:"contexts"`
			} `json:"required_status_checks"`
			Admins struct {
				Enabled bool `json:"enabled"`
			} `json:"enforce_admins"`
		}
		if _, err := g.call(ctx, "GET", repoPath(p)+"/branches/"+url.PathEscape(p["branch"])+"/protection", nil, &b); err != nil {
			return nil, fmt.Errorf("branch protection: %w", err)
		}
		f["Required reviews"], f["Required checks"], f["Applies to admins"] = "0", "none", "no"
		if b.Reviews != nil {
			f["Required reviews"] = fmt.Sprint(b.Reviews.Count)
		}
		if b.Checks != nil && len(b.Checks.Contexts) > 0 {
			f["Required checks"] = strings.Join(b.Checks.Contexts, ", ")
		}
		if b.Admins.Enabled {
			f["Applies to admins"] = "yes"
		}
	case "github.repository.add_admin", "github.repository.remove_collaborator":
		var u struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		}
		if _, err := g.call(ctx, "GET", "/users/"+url.PathEscape(p["username"]), nil, &u); err != nil {
			return nil, fmt.Errorf("user: %w", err)
		}
		var perm struct {
			Permission string `json:"permission"`
		}
		status, err := g.call(ctx, "GET", repoPath(p)+"/collaborators/"+url.PathEscape(p["username"])+"/permission", nil, &perm)
		if status == 404 {
			perm.Permission = "none"
		} else if err != nil {
			return nil, fmt.Errorf("current access: %w", err)
		}
		if op == "github.repository.remove_collaborator" && (status == 404 || perm.Permission == "none") {
			return nil, errors.New("this person has no access to the repository")
		}
		f["User ID"], f["Current access"] = fmt.Sprint(u.ID), perm.Permission
	default:
		return nil, errors.New("operation not supported")
	}
	return f, nil
}

func (g *GitHub) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	if err := g.listed(p); err != nil {
		return "", err
	}
	switch op {
	case "github.branch_protection.remove":
		_, err := g.call(ctx, "DELETE", repoPath(p)+"/branches/"+url.PathEscape(p["branch"])+"/protection", nil, nil)
		return "Branch protection removed", err
	case "github.repository.add_admin":
		status, err := g.call(ctx, "PUT", repoPath(p)+"/collaborators/"+url.PathEscape(p["username"]), map[string]string{"permission": "admin"}, nil)
		if status == 201 {
			return "Invitation sent; access starts when it is accepted", nil
		}
		return "Admin access granted", err
	case "github.repository.remove_collaborator":
		_, err := g.call(ctx, "DELETE", repoPath(p)+"/collaborators/"+url.PathEscape(p["username"]), nil, nil)
		return "Access removed", err
	case "github.repository.delete":
		_, err := g.call(ctx, "DELETE", repoPath(p), nil, nil)
		return "Repository deleted", err
	case "github.repository.make_public":
		var now struct {
			Private *bool `json:"private"`
		}
		if _, err := g.call(ctx, "PATCH", repoPath(p), map[string]bool{"private": false}, &now); err != nil {
			return "", err
		}
		if now.Private == nil || *now.Private {
			return "", fmt.Errorf("%w: GitHub did not confirm the change", errUnknown)
		}
		return "Repository is now public", nil
	}
	return "", errors.New("operation not supported")
}

func none(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
