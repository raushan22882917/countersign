package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AI provider accounts (keys, spending and people) and staff records.

func day(at int64) string {
	if at == 0 {
		return "none"
	}
	return time.Unix(at, 0).UTC().Format("2006-01-02")
}

// OpenAI works on one API organisation, with an admin key.
type OpenAI struct{ *client }

func newOpenAI(c AccountCfg) (*OpenAI, error) {
	if c.Scope != "" {
		return nil, errors.New("scope is not valid")
	}
	h, err := newBooks("OpenAI", "https://api.openai.com/v1/organization", c)
	if err != nil {
		return nil, err
	}
	return &OpenAI{h}, nil
}

func (o *OpenAI) Check(ctx context.Context) error {
	_, err := o.call(ctx, http.MethodGet, "/projects?limit=1", nil, nil)
	return err
}

type openaiLimit struct {
	Amount   *int64 `json:"threshold_amount"` // cents
	Currency string
	Interval string
}

func openaiLimitPath(p map[string]string) string {
	if p["project_id"] == "" {
		return "/spend_limit"
	}
	return "/projects/" + p["project_id"] + "/spend_limit"
}

func (o *OpenAI) project(ctx context.Context, id string) (name string, err error) {
	var v struct{ ID, Name, Status string }
	if _, err := o.call(ctx, http.MethodGet, "/projects/"+id, nil, &v); err != nil {
		return "", err
	}
	if v.ID != id || v.Status == "" {
		return "", unreadable("OpenAI")
	}
	if v.Status != "active" {
		return "", errors.New("this project is already archived")
	}
	return orNone(v.Name), nil
}

type openaiUser struct{ ID, Name, Email, Role string }

func (o *OpenAI) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "openai.organization.spend_limit", "openai.project.spend_limit":
		f := map[string]string{}
		if op == "openai.project.spend_limit" {
			name, err := o.project(ctx, p["project_id"])
			if err != nil {
				return nil, err
			}
			f["Project"] = name
		}
		want, err := units(p["amount"], "usd")
		if err != nil {
			return nil, err
		}
		var v openaiLimit
		status, err := o.call(ctx, http.MethodGet, openaiLimitPath(p), nil, &v)
		if status == http.StatusNotFound { // OpenAI's answer when no limit is set
			f["Monthly limit now"] = "none"
			return f, nil
		}
		if err != nil {
			return nil, err
		}
		if v.Amount == nil || v.Currency != "USD" || v.Interval != "month" {
			return nil, unreadable("OpenAI")
		}
		if *v.Amount == want {
			return nil, errors.New("the limit already has this amount")
		}
		f["Monthly limit now"] = money(*v.Amount, "usd")
		return f, nil
	case "openai.project.archive":
		name, err := o.project(ctx, p["project_id"])
		if err != nil {
			return nil, err
		}
		return map[string]string{"Project": name}, nil
	case "openai.key.delete":
		name, err := o.project(ctx, p["project_id"])
		if err != nil {
			return nil, err
		}
		var v struct {
			ID, Name string
			Hint     string `json:"redacted_value"`
			Created  int64  `json:"created_at"`
			Owner    struct {
				Type    string
				User    struct{ Name, Email string }
				Service struct{ Name string } `json:"service_account"`
			}
		}
		if _, err := o.call(ctx, http.MethodGet, "/projects/"+p["project_id"]+"/api_keys/"+p["key_id"], nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["key_id"] || v.Hint == "" {
			return nil, unreadable("OpenAI")
		}
		owner := v.Owner.User.Email
		if owner == "" {
			owner = v.Owner.User.Name
		}
		if v.Owner.Type == "service_account" {
			owner = "service account " + v.Owner.Service.Name
		}
		return map[string]string{"Name": orNone(v.Name), "Key": v.Hint, "Project": name, "Owner": orNone(owner), "Created": day(v.Created)}, nil
	case "openai.member.make_owner", "openai.member.remove":
		var v openaiUser
		if _, err := o.call(ctx, http.MethodGet, "/users/"+p["user_id"], nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["user_id"] || v.Role == "" {
			return nil, unreadable("OpenAI")
		}
		if op == "openai.member.make_owner" && v.Role == "owner" {
			return nil, errors.New("this person is already an owner")
		}
		return map[string]string{"Name": orNone(v.Name), "Email": orNone(v.Email), "Role now": v.Role}, nil
	}
	return nil, errors.New("operation not supported")
}

func (o *OpenAI) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "openai.organization.spend_limit", "openai.project.spend_limit":
		n, err := units(p["amount"], "usd")
		if err != nil {
			return "", err
		}
		var v openaiLimit
		if _, err := o.call(ctx, http.MethodPost, openaiLimitPath(p), map[string]any{"threshold_amount": n, "currency": "USD", "interval": "month"}, &v); err != nil {
			return "", err
		}
		if v.Amount == nil || *v.Amount != n {
			return "", notConfirmed("OpenAI")
		}
		return "Monthly limit is now " + money(n, "usd"), nil
	case "openai.project.archive":
		var v struct{ ID, Status string }
		if _, err := o.call(ctx, http.MethodPost, "/projects/"+p["project_id"]+"/archive", nil, &v); err != nil {
			return "", err
		}
		if v.ID != p["project_id"] || v.Status != "archived" {
			return "", notConfirmed("OpenAI")
		}
		return "Project archived", nil
	case "openai.member.make_owner":
		var v openaiUser
		if _, err := o.call(ctx, http.MethodPost, "/users/"+p["user_id"], map[string]string{"role": "owner"}, &v); err != nil {
			return "", err
		}
		if v.ID != p["user_id"] || v.Role != "owner" {
			return "", notConfirmed("OpenAI")
		}
		return "This person is now an owner", nil
	case "openai.key.delete", "openai.member.remove":
		at, id, done := "/users/"+p["user_id"], p["user_id"], "Person removed"
		if op == "openai.key.delete" {
			at, id, done = "/projects/"+p["project_id"]+"/api_keys/"+p["key_id"], p["key_id"], "Key deleted"
		}
		var v struct {
			ID      string
			Deleted bool
		}
		if _, err := o.call(ctx, http.MethodDelete, at, nil, &v); err != nil {
			return "", err
		}
		if !v.Deleted || v.ID != id {
			return "", notConfirmed("OpenAI")
		}
		return done, nil
	}
	return "", errors.New("operation not supported")
}

// Anthropic works on one Claude Console or Claude Enterprise organisation.
// Keys and workspaces exist only in the first, spending limits only in the second.
type Anthropic struct{ *client }

func newAnthropic(c AccountCfg) (*Anthropic, error) {
	if c.Scope != "" {
		return nil, errors.New("scope is not valid")
	}
	h, err := newBooks("Claude", "https://api.anthropic.com/v1/organizations", c)
	if err != nil {
		return nil, err
	}
	h.keyHeader = "x-api-key"
	h.headers["anthropic-version"] = "2026-10-21"
	return &Anthropic{h}, nil
}

func (a *Anthropic) Check(ctx context.Context) error {
	_, err := a.call(ctx, http.MethodGet, "/me", nil, nil)
	return err
}

func (a *Anthropic) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	date := func(s string) string { d, _, _ := strings.Cut(s, "T"); return orNone(d) }
	switch op {
	case "anthropic.key.disable":
		var v struct {
			ID, Name, Status string
			Hint             string `json:"partial_key_hint"`
			Kind             string `json:"key_type"`
			Created          string `json:"created_at"`
			Expires          string `json:"expires_at"`
		}
		if _, err := a.call(ctx, http.MethodGet, "/api_keys/"+p["key_id"], nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["key_id"] || v.Status == "" {
			return nil, unreadable("Claude")
		}
		if v.Status != "active" {
			return nil, errors.New("this key is already " + v.Status)
		}
		kind := map[string]string{"legacy_admin": "admin key", "legacy_workspace": "workspace key", "service_account": "service account key", "user": "personal key"}[v.Kind]
		return map[string]string{"Name": orNone(v.Name), "Key": orNone(v.Hint), "Kind": orNone(kind), "Created": date(v.Created), "Ends": date(v.Expires)}, nil
	case "anthropic.workspace.archive":
		var v struct {
			ID, Name string
			Created  string `json:"created_at"`
			Archived string `json:"archived_at"`
		}
		if _, err := a.call(ctx, http.MethodGet, "/workspaces/"+p["workspace_id"], nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["workspace_id"] || v.Name == "" {
			return nil, unreadable("Claude")
		}
		if v.Archived != "" {
			return nil, errors.New("this workspace is already archived")
		}
		return map[string]string{"Workspace": v.Name, "Created": date(v.Created)}, nil
	case "anthropic.member.remove":
		var v struct{ ID, Name, Email, Role string }
		if _, err := a.call(ctx, http.MethodGet, "/users/"+p["user_id"], nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["user_id"] || v.Role == "" {
			return nil, unreadable("Claude")
		}
		if v.Role == "admin" {
			return nil, errors.New("Claude does not let admins be removed this way. Change their role in the Console first")
		}
		return map[string]string{"Name": orNone(v.Name), "Email": orNone(v.Email), "Role": strings.ReplaceAll(v.Role, "_", " ")}, nil
	case "anthropic.member.spend_limit":
		v, err := a.limit(ctx, p["user_id"])
		if err != nil {
			return nil, err
		}
		n, err := units(p["amount"], strings.ToLower(v.Currency))
		if err != nil {
			return nil, err
		}
		now := "no limit"
		if v.Amount != nil {
			old, err := strconv.ParseInt(*v.Amount, 10, 64)
			if err != nil {
				return nil, unreadable("Claude")
			}
			if old == n && v.Source.Type == "user" {
				return nil, errors.New("the limit already has this amount")
			}
			now = money(old, strings.ToLower(v.Currency))
		}
		from := map[string]string{"user": "this person’s own limit", "seat_tier": "the seat", "rbac_group": "the group", "organization": "the organisation"}[v.Source.Type]
		return map[string]string{"Name": orNone(v.Actor.Name), "Email": orNone(v.Actor.Email), "Monthly limit now": now, "Set by": orNone(from), "Currency": v.Currency}, nil
	}
	return nil, errors.New("operation not supported")
}

type claudeLimit struct {
	Scope struct {
		User string `json:"user_id"`
	}
	Actor struct {
		Name  string
		Email string `json:"email_address"`
	}
	Amount           *string // in the smallest unit; null is unlimited
	Currency, Period string
	Source           struct{ Type string }
}

func (a *Anthropic) limit(ctx context.Context, user string) (l claudeLimit, err error) {
	var v struct{ Data []claudeLimit }
	if _, err = a.call(ctx, http.MethodGet, "/spend_limits/effective?"+url.Values{"user_ids[]": {user}}.Encode(), nil, &v); err != nil {
		return
	}
	if len(v.Data) == 0 {
		return l, errors.New("this person is not a member")
	}
	if l = v.Data[0]; len(v.Data) != 1 || l.Scope.User != user || len(l.Currency) != 3 || l.Period != "monthly" {
		return l, unreadable("Claude")
	}
	return
}

func (a *Anthropic) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "anthropic.key.disable":
		var v struct{ ID, Status string }
		if _, err := a.call(ctx, http.MethodPost, "/api_keys/"+p["key_id"], map[string]string{"status": "inactive"}, &v); err != nil {
			return "", err
		}
		if v.ID != p["key_id"] || v.Status != "inactive" {
			return "", notConfirmed("Claude")
		}
		return "Key turned off", nil
	case "anthropic.workspace.archive":
		var v struct {
			ID       string
			Archived string `json:"archived_at"`
		}
		if _, err := a.call(ctx, http.MethodPost, "/workspaces/"+p["workspace_id"]+"/archive", nil, &v); err != nil {
			return "", err
		}
		if v.ID != p["workspace_id"] || v.Archived == "" {
			return "", notConfirmed("Claude")
		}
		return "Workspace archived", nil
	case "anthropic.member.remove":
		var v struct {
			Type string
			User string `json:"user_id"`
		}
		if _, err := a.call(ctx, http.MethodDelete, "/users/"+p["user_id"], nil, &v); err != nil {
			return "", err
		}
		if v.Type != "user_deleted" || v.User != p["user_id"] {
			return "", notConfirmed("Claude")
		}
		return "Person removed", nil
	case "anthropic.member.spend_limit":
		now, err := a.limit(ctx, p["user_id"])
		if err != nil {
			return "", err
		}
		n, err := units(p["amount"], strings.ToLower(now.Currency))
		if err != nil {
			return "", err
		}
		var v claudeLimit
		in := map[string]any{"scope": map[string]string{"type": "user", "user_id": p["user_id"]}, "amount": strconv.FormatInt(n, 10)}
		if _, err := a.call(ctx, http.MethodPost, "/spend_limits", in, &v); err != nil {
			return "", err
		}
		if v.Scope.User != p["user_id"] || v.Amount == nil || *v.Amount != strconv.FormatInt(n, 10) {
			return "", notConfirmed("Claude")
		}
		return "Monthly limit is now " + money(n, strings.ToLower(now.Currency)), nil
	}
	return "", errors.New("operation not supported")
}

// BambooHR works on the staff records its key's owner may change.
type BambooHR struct{ *client }

var bambooCompany = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func newBambooHR(c AccountCfg) (*BambooHR, error) {
	if !bambooCompany.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	h, err := newBooks("BambooHR", "https://"+c.Scope+".bamboohr.com/api", c)
	if err != nil {
		return nil, err
	}
	h.scheme = "Basic"
	h.auth = func(_ context.Context, key string) (string, error) {
		return base64.StdEncoding.EncodeToString([]byte(key + ":x")), nil
	}
	return &BambooHR{h}, nil
}

func (b *BambooHR) Check(ctx context.Context) error {
	_, err := b.call(ctx, http.MethodGet, "/v1/meta/fields", nil, nil)
	return err
}

// ends says whether the record holds an end of employment on this date.
func (b *BambooHR) ends(ctx context.Context, p map[string]string) (bool, error) {
	var rows []struct{ Date, EmploymentStatus string }
	if _, err := b.call(ctx, http.MethodGet, "/v1/employees/"+p["employee"]+"/tables/employmentStatus", nil, &rows); err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Date == p["date"] && r.EmploymentStatus == "Terminated" {
			return true, nil
		}
	}
	return false, nil
}

func (b *BambooHR) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if op != "bamboohr.employee.terminate" && op != "bamboohr.employee.delete" {
		return nil, errors.New("operation not supported")
	}
	var v struct{ ID, DisplayName, JobTitle, Department, HireDate, EmploymentHistoryStatus string }
	if _, err := b.call(ctx, http.MethodGet, "/v1/employees/"+p["employee"]+"?fields=displayName,jobTitle,department,hireDate,employmentHistoryStatus", nil, &v); err != nil {
		return nil, err
	}
	if v.ID != p["employee"] {
		return nil, unreadable("BambooHR")
	}
	// BambooHR leaves out what the key's owner may not see, without saying so.
	if v.DisplayName == "" || v.EmploymentHistoryStatus == "" {
		return nil, errors.New("this key cannot see the employee’s name or status, so approvers could not tell who it is")
	}
	if op == "bamboohr.employee.terminate" {
		if _, err := time.Parse("2006-01-02", p["date"]); err != nil {
			return nil, errors.New("the date is not valid")
		}
		if v.EmploymentHistoryStatus == "Terminated" {
			return nil, errors.New("this person’s employment has already ended")
		}
		if done, err := b.ends(ctx, p); err != nil {
			return nil, err
		} else if done {
			return nil, errors.New("this person’s employment already ends on that date")
		}
	}
	return map[string]string{"Employee": v.DisplayName, "Job title": orNone(v.JobTitle), "Department": orNone(v.Department), "Hired": orNone(v.HireDate), "Status now": v.EmploymentHistoryStatus}, nil
}

func (b *BambooHR) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "bamboohr.employee.delete":
		if _, err := b.call(ctx, http.MethodDelete, "/v1/employees/"+p["employee"], nil, nil); err != nil {
			return "", err
		}
		return "Employee record deleted", nil
	case "bamboohr.employee.terminate":
		if _, err := b.call(ctx, http.MethodPost, "/v1_1/employees/"+p["employee"]+"/tables/employmentStatus", map[string]string{"date": p["date"], "employmentStatus": "Terminated"}, nil); err != nil {
			return "", err
		}
		// BambooHR answers without saying what it saved, so read it back.
		if done, err := b.ends(ctx, p); err != nil || !done {
			return "", notConfirmed("BambooHR")
		}
		return "Employment ends on " + p["date"], nil
	}
	return "", errors.New("operation not supported")
}
