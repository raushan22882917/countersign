package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Okta works in one organisation, at the address its scope names.
type Okta struct{ *client }

var oktaHost = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}\.(okta|okta-emea|oktapreview|okta-gov)\.com$`)

func newOkta(c AccountCfg) (*Okta, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	if !oktaHost.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	o := &Okta{newClient("Okta", "https://"+c.Scope, c.TokenFile, map[string]string{"Accept": "application/json"})}
	o.scheme = "SSWS"
	return o, nil
}

func (o *Okta) Check(ctx context.Context) error {
	_, err := o.call(ctx, http.MethodGet, "/api/v1/users?limit=1", nil, nil)
	return err
}

func (o *Okta) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "okta.user.suspend", "okta.user.deactivate", "okta.user.grant_role":
	default:
		return nil, errors.New("operation not supported")
	}
	var u struct {
		ID, Status, Created string
		Profile             struct{ Login, FirstName, LastName string }
	}
	at := "/api/v1/users/" + url.PathEscape(p["user_id"])
	if _, err := o.call(ctx, http.MethodGet, at, nil, &u); err != nil {
		return nil, err
	}
	if u.ID != p["user_id"] || u.Profile.Login == "" || u.Status == "" {
		return nil, errors.New("Okta sent an answer that could not be read")
	}
	if op == "okta.user.suspend" && u.Status != "ACTIVE" {
		return nil, fmt.Errorf("only active users can be suspended (%s)", u.Status)
	}
	if u.Status == "DEPROVISIONED" {
		return nil, errors.New("this user is already deactivated")
	}
	// What the person can do matters for all three operations.
	var roles *[]struct{ Type, Label string }
	if _, err := o.call(ctx, http.MethodGet, at+"/roles", nil, &roles); err != nil {
		return nil, err
	}
	if roles == nil {
		return nil, errors.New("Okta sent an answer that could not be read")
	}
	names := []string{}
	for _, r := range *roles {
		if r.Type == p["role"] {
			return nil, errors.New("this user already has that role")
		}
		if r.Label == "" {
			r.Label = r.Type
		}
		names = append(names, r.Label)
	}
	slices.Sort(names)
	return map[string]string{"Name": orNone(strings.TrimSpace(u.Profile.FirstName + " " + u.Profile.LastName)), "Signs in as": u.Profile.Login, "Status": u.Status, "Admin roles now": orNone(strings.Join(names, ", ")), "Created": orNone(u.Created)}, nil
}

func (o *Okta) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	at, done := "/api/v1/users/"+url.PathEscape(p["user_id"]), ""
	var body any
	switch op {
	case "okta.user.suspend":
		at, done = at+"/lifecycle/suspend", "User suspended"
	case "okta.user.deactivate":
		at, done = at+"/lifecycle/deactivate", "User deactivated"
	case "okta.user.grant_role":
		at, done, body = at+"/roles", "Role granted", map[string]string{"type": p["role"]}
	default:
		return "", errors.New("operation not supported")
	}
	if _, err := o.call(ctx, http.MethodPost, at, body, nil); err != nil {
		return "", err
	}
	return done, nil
}

// Entra manages one Microsoft Entra ID directory through Microsoft Graph.
type Entra struct{ *client }

func newEntra(c AccountCfg) (*Entra, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	e := &Entra{newClient("Microsoft", "https://graph.microsoft.com/v1.0", c.TokenFile, map[string]string{"Accept": "application/json"})}
	e.auth = azureSignIn(e.http, "https://graph.microsoft.com/.default")
	return e, nil
}

func (e *Entra) Check(ctx context.Context) error {
	_, err := e.call(ctx, http.MethodGet, "/users?$top=1&$select=id", nil, nil)
	return err
}

func (e *Entra) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "entra.user.disable", "entra.user.delete", "entra.role.grant":
	default:
		return nil, errors.New("operation not supported")
	}
	var u struct {
		ID, DisplayName, UserPrincipalName, UserType, CreatedDateTime string
		AccountEnabled                                                *bool
	}
	if _, err := e.call(ctx, http.MethodGet, "/users/"+p["user_id"]+"?$select=id,displayName,userPrincipalName,userType,createdDateTime,accountEnabled", nil, &u); err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.ID, p["user_id"]) || u.UserPrincipalName == "" || u.AccountEnabled == nil {
		return nil, errors.New("Microsoft sent an answer that could not be read")
	}
	if op == "entra.user.disable" && !*u.AccountEnabled {
		return nil, errors.New("this user is already blocked")
	}
	f := map[string]string{"Name": orNone(u.DisplayName), "Signs in as": u.UserPrincipalName, "Kind": orNone(u.UserType), "Can sign in": map[bool]string{true: "yes", false: "no"}[*u.AccountEnabled], "Created": orNone(u.CreatedDateTime)}
	if op == "entra.role.grant" {
		var r struct {
			DisplayName, Description string
			IsEnabled                *bool
		}
		if _, err := e.call(ctx, http.MethodGet, "/roleManagement/directory/roleDefinitions/"+p["role_id"], nil, &r); err != nil {
			return nil, err
		}
		if r.DisplayName == "" {
			return nil, errors.New("Microsoft sent an answer that could not be read")
		}
		if r.IsEnabled != nil && !*r.IsEnabled {
			return nil, errors.New("this role is turned off")
		}
		f["Role"], f["What the role can do"], f["Applies to"] = r.DisplayName, orNone(r.Description), "the whole directory"
	}
	return f, nil
}

func (e *Entra) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "entra.user.disable":
		if _, err := e.call(ctx, http.MethodPatch, "/users/"+p["user_id"], map[string]bool{"accountEnabled": false}, nil); err != nil {
			return "", err
		}
		return "User blocked from signing in", nil
	case "entra.user.delete":
		if _, err := e.call(ctx, http.MethodDelete, "/users/"+p["user_id"], nil, nil); err != nil {
			return "", err
		}
		return "User deleted", nil
	case "entra.role.grant":
		var out struct{ ID string }
		if _, err := e.call(ctx, http.MethodPost, "/roleManagement/directory/roleAssignments", map[string]string{"principalId": p["user_id"], "roleDefinitionId": p["role_id"], "directoryScopeId": "/"}, &out); err != nil {
			return "", err
		}
		if out.ID == "" {
			return "", fmt.Errorf("%w: Microsoft did not confirm the change", errUnknown)
		}
		return "Role granted", nil
	}
	return "", errors.New("operation not supported")
}

// Workspace manages the users of one Google Workspace. Its service account
// acts as the administrator that the scope names.
type Workspace struct {
	*client
	admin string
}

var workspaceAdmin = regexp.MustCompile(`^[a-z0-9._+-]{1,64}@[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63}){1,5}$`)

func newWorkspace(c AccountCfg) (*Workspace, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	if !workspaceAdmin.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	w := &Workspace{newClient("Google", "https://admin.googleapis.com/admin/directory/v1", c.TokenFile, map[string]string{"Accept": "application/json"}), c.Scope}
	w.auth = googleSignIn(w.http, "https://www.googleapis.com/auth/admin.directory.user", c.Scope)
	return w, nil
}

type workspaceUser struct {
	ID, PrimaryEmail, OrgUnitPath, CreationTime string
	Name                                        struct{ FullName string }
	Suspended, IsAdmin, IsDelegatedAdmin        bool
}

func (w *Workspace) user(ctx context.Context, email string) (u workspaceUser, err error) {
	if _, err = w.call(ctx, http.MethodGet, "/users/"+url.PathEscape(email), nil, &u); err != nil {
		return
	}
	if u.ID == "" || u.PrimaryEmail == "" {
		return u, errors.New("Google sent an answer that could not be read")
	}
	if !strings.EqualFold(u.PrimaryEmail, email) {
		return u, fmt.Errorf("that is another address of %s. Use the main one", u.PrimaryEmail)
	}
	return
}

func (w *Workspace) Check(ctx context.Context) error {
	_, err := w.user(ctx, w.admin)
	return err
}

func (w *Workspace) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "googleworkspace.user.suspend", "googleworkspace.user.delete", "googleworkspace.user.make_admin":
	default:
		return nil, errors.New("operation not supported")
	}
	if op != "googleworkspace.user.make_admin" && strings.EqualFold(p["email"], w.admin) {
		return nil, errors.New("Countersign acts as this administrator, so it cannot remove them")
	}
	u, err := w.user(ctx, p["email"])
	if err != nil {
		return nil, err
	}
	if op == "googleworkspace.user.suspend" && u.Suspended {
		return nil, errors.New("this user is already suspended")
	}
	if op == "googleworkspace.user.make_admin" && u.IsAdmin {
		return nil, errors.New("this user is already a super administrator")
	}
	admin := "no"
	if u.IsAdmin {
		admin = "super administrator"
	} else if u.IsDelegatedAdmin {
		admin = "some rights"
	}
	return map[string]string{"Name": orNone(u.Name.FullName), "User ID": u.ID, "Administrator now": admin, "Suspended": map[bool]string{true: "yes", false: "no"}[u.Suspended], "Unit": orNone(u.OrgUnitPath), "Created": orNone(u.CreationTime)}, nil
}

func (w *Workspace) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	// The permanent ID, so that a renamed address cannot point at someone else.
	if op != "googleworkspace.user.make_admin" && strings.EqualFold(p["email"], w.admin) {
		return "", errors.New("Countersign acts as this administrator, so it cannot remove them")
	}
	u, err := w.user(ctx, p["email"])
	if err != nil {
		return "", err
	}
	at := "/users/" + url.PathEscape(u.ID)
	switch op {
	case "googleworkspace.user.suspend":
		var out workspaceUser
		if _, err := w.call(ctx, http.MethodPut, at, map[string]bool{"suspended": true}, &out); err != nil {
			return "", err
		}
		if !out.Suspended {
			return "", fmt.Errorf("%w: Google did not confirm the change", errUnknown)
		}
		return "User suspended", nil
	case "googleworkspace.user.delete":
		if _, err := w.call(ctx, http.MethodDelete, at, nil, nil); err != nil {
			return "", err
		}
		return "User deleted", nil
	case "googleworkspace.user.make_admin":
		if _, err := w.call(ctx, http.MethodPost, at+"/makeAdmin", map[string]bool{"status": true}, nil); err != nil {
			return "", err
		}
		return "User is now a super administrator", nil
	}
	return "", errors.New("operation not supported")
}
