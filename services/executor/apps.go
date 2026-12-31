package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Slack answers 200 even when it refuses, with the reason in the body.
type Slack struct{ *client }

func newSlack(base string, c AccountCfg) (*Slack, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Slack{newClient("Slack", base, c.TokenFile, map[string]string{"Accept": "application/json"})}, nil
}

// slackUnsure are errors after which part of the change may have happened.
var slackUnsure = map[string]bool{"internal_error": true, "fatal_error": true, "service_unavailable": true, "request_timeout": true}

func (s *Slack) ask(ctx context.Context, method, path string, in, out any) error {
	var raw json.RawMessage
	if _, err := s.call(ctx, method, path, in, &raw); err != nil {
		return err
	}
	var v struct {
		OK    *bool
		Error string
	}
	if json.Unmarshal(raw, &v) != nil || v.OK == nil || *v.OK && out != nil && json.Unmarshal(raw, out) != nil {
		err := errors.New("Slack sent an answer that could not be read")
		if method != http.MethodGet {
			err = fmt.Errorf("%w: %s", errUnknown, err)
		}
		return err
	}
	if *v.OK {
		return nil
	}
	if method != http.MethodGet && slackUnsure[v.Error] {
		return fmt.Errorf("%w: Slack reported %s", errUnknown, v.Error)
	}
	return errors.New("Slack refused: " + orNone(v.Error))
}

func (s *Slack) Check(ctx context.Context) error {
	return s.ask(ctx, http.MethodGet, "/conversations.list?limit=1", nil, nil)
}

func (s *Slack) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if op != "slack.channel.archive" && op != "slack.channel.invite_outsider" {
		return nil, errors.New("operation not supported")
	}
	var v struct {
		Channel struct {
			ID, Name string
			Private  bool `json:"is_private"`
			Archived bool `json:"is_archived"`
			Outside  bool `json:"is_ext_shared"`
			Created  int64
		}
	}
	if err := s.ask(ctx, http.MethodGet, "/conversations.info?channel="+url.QueryEscape(p["channel"]), nil, &v); err != nil {
		return nil, err
	}
	c := v.Channel
	if c.ID != p["channel"] || c.Name == "" {
		return nil, errors.New("Slack sent an answer that could not be read")
	}
	if c.Archived {
		return nil, errors.New("this channel is archived")
	}
	yes := map[bool]string{true: "yes", false: "no"}
	return map[string]string{"Name": "#" + c.Name, "Private": yes[c.Private], "Already shared outside the company": yes[c.Outside], "Created": time.Unix(c.Created, 0).UTC().Format("2006-01-02")}, nil
}

func (s *Slack) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "slack.channel.archive":
		if err := s.ask(ctx, http.MethodPost, "/conversations.archive", map[string]string{"channel": p["channel"]}, nil); err != nil {
			return "", err
		}
		return "Channel archived", nil
	case "slack.channel.invite_outsider":
		// external_limited keeps the guest from inviting others.
		if err := s.ask(ctx, http.MethodPost, "/conversations.inviteShared", map[string]any{"channel": p["channel"], "emails": []string{p["email"]}, "external_limited": true}, nil); err != nil {
			return "", err
		}
		return "Invitation sent", nil
	}
	return "", errors.New("operation not supported")
}

// Notion can only move things to the trash. Its API cannot delete for good.
type Notion struct{ *client }

func newNotion(base string, c AccountCfg) (*Notion, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Notion{newClient("Notion", base, c.TokenFile, map[string]string{"Accept": "application/json", "Notion-Version": "2026-03-11"})}, nil
}

func (n *Notion) Check(ctx context.Context) error {
	_, err := n.call(ctx, http.MethodGet, "/v1/users/me", nil, nil)
	return err
}

type notionText []struct {
	Text string `json:"plain_text"`
}

func (t notionText) String() (s string) {
	for _, x := range t {
		s += x.Text
	}
	return orNone(s)
}

type notionItem struct {
	ID         string
	URL        string
	Public     string `json:"public_url"`
	Created    string `json:"created_time"`
	Trash      *bool  `json:"in_trash"`
	Title      notionText
	Properties map[string]struct {
		Type  string
		Title notionText
	}
	Sources []struct{ Name string } `json:"data_sources"`
}

func notionPath(op string, p map[string]string) (path, id string, err error) {
	switch op {
	case "notion.page.trash":
		return "/v1/pages/" + p["page_id"], p["page_id"], nil
	case "notion.database.trash":
		return "/v1/databases/" + p["database_id"], p["database_id"], nil
	}
	return "", "", errors.New("operation not supported")
}

func (n *Notion) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	path, id, err := notionPath(op, p)
	if err != nil {
		return nil, err
	}
	var v notionItem
	if _, err := n.call(ctx, http.MethodGet, path, nil, &v); err != nil {
		return nil, err
	}
	if strings.ReplaceAll(v.ID, "-", "") != id || v.Trash == nil {
		return nil, errors.New("Notion sent an answer that could not be read")
	}
	if *v.Trash {
		return nil, errors.New("this is already in the trash")
	}
	f := map[string]string{"Address": orNone(v.URL), "Published on the web": orNone(v.Public), "Created": orNone(v.Created)}
	if op == "notion.database.trash" {
		names := []string{}
		for _, s := range v.Sources {
			names = append(names, orNone(s.Name))
		}
		f["Title"], f["Tables inside"] = v.Title.String(), orNone(strings.Join(names, ", "))
		return f, nil
	}
	f["Title"] = "none"
	for _, x := range v.Properties {
		if x.Type == "title" {
			f["Title"] = x.Title.String()
		}
	}
	var inside struct {
		More    bool `json:"has_more"`
		Results *[]struct {
			Page     *struct{ Title string } `json:"child_page"`
			Database *struct{ Title string } `json:"child_database"`
		}
	}
	if _, err := n.call(ctx, http.MethodGet, "/v1/blocks/"+id+"/children?page_size=100", nil, &inside); err != nil {
		return nil, err
	}
	if inside.Results == nil {
		return nil, errors.New("Notion sent an answer that could not be read")
	}
	names := []string{}
	for _, x := range *inside.Results {
		if x.Page != nil {
			names = append(names, orNone(x.Page.Title))
		} else if x.Database != nil {
			names = append(names, orNone(x.Database.Title)+" (database)")
		}
	}
	switch {
	case len(names) > 0:
		f["Pages directly inside"] = summary(names, inside.More)
	case inside.More:
		f["Pages directly inside"] = "none in its first 100 blocks"
	default:
		f["Pages directly inside"] = "none"
	}
	return f, nil
}

func (n *Notion) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	path, _, err := notionPath(op, p)
	if err != nil {
		return "", err
	}
	var v notionItem
	if _, err := n.call(ctx, http.MethodPatch, path, map[string]bool{"in_trash": true}, &v); err != nil {
		return "", err
	}
	if v.Trash == nil || !*v.Trash {
		return "", fmt.Errorf("%w: Notion did not confirm the change", errUnknown)
	}
	return "Moved to the trash", nil
}

// Salesforce works in one organisation, at the address its scope names.
type Salesforce struct{ *client }

var (
	salesforceHost = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}(\.[a-z]{2,20})?\.my\.salesforce\.com$`)
	salesforceKey  = regexp.MustCompile(`^([A-Za-z0-9._]{20,300}):([A-Za-z0-9]{16,200})$`)
	// What deleting a record takes with it, by the field that points back to it.
	salesforceInside = map[string][][3]string{"Account": {{"Contacts", "Contact", "AccountId"}, {"Opportunities", "Opportunity", "AccountId"}, {"Cases", "Case", "AccountId"}}}
	salesforceNames  = map[string]string{"Account": "Name", "Contact": "Name", "Lead": "Name", "Opportunity": "Name", "Case": "CaseNumber"}
)

const salesforceData = "/services/data/v68.0"

func newSalesforce(c AccountCfg) (*Salesforce, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	if !salesforceHost.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	s := &Salesforce{newClient("Salesforce", "https://"+c.Scope, c.TokenFile, map[string]string{"Accept": "application/json"})}
	kept := &signIn{}
	s.auth = func(ctx context.Context, key string) (string, error) {
		m := salesforceKey.FindStringSubmatch(key)
		if m == nil {
			return "", errors.New("the Salesforce key file is damaged")
		}
		return kept.get(key, func() (string, int, error) {
			token, seconds, err := fetchToken(ctx, s.http, "Salesforce", s.base+"/services/oauth2/token", url.Values{"grant_type": {"client_credentials"}, "client_id": {m[1]}, "client_secret": {m[2]}})
			if seconds == 0 {
				seconds = 600 // Salesforce does not say when the token ends
			}
			return token, seconds, err
		})
	}
	return s, nil
}

func (s *Salesforce) Check(ctx context.Context) error {
	_, err := s.query(ctx, "SELECT Id FROM User LIMIT 1", nil)
	return err
}

// query runs one search. Values put into q must have passed the catalogue's patterns.
func (s *Salesforce) query(ctx context.Context, q string, out any) (int, error) {
	var v struct {
		Total   *int `json:"totalSize"`
		Records json.RawMessage
	}
	if _, err := s.call(ctx, http.MethodGet, salesforceData+"/query?q="+url.QueryEscape(q), nil, &v); err != nil {
		return 0, err
	}
	if v.Total == nil || out != nil && json.Unmarshal(v.Records, out) != nil {
		return 0, errors.New("Salesforce sent an answer that could not be read")
	}
	return *v.Total, nil
}

func (s *Salesforce) user(ctx context.Context, id string) (map[string]string, error) {
	var u []struct {
		Name, Username string
		IsActive       bool
		Profile        *struct{ Name string }
	}
	if _, err := s.query(ctx, "SELECT Name, Username, IsActive, Profile.Name FROM User WHERE Id = '"+id+"'", &u); err != nil {
		return nil, err
	}
	if len(u) != 1 || u[0].Username == "" {
		return nil, errors.New("there is no such user, or this key cannot see them")
	}
	if !u[0].IsActive {
		return nil, errors.New("this user is not active")
	}
	f := map[string]string{"User": u[0].Name, "Username": u[0].Username, "Profile": "none"}
	if u[0].Profile != nil {
		f["Profile"] = orNone(u[0].Profile.Name)
	}
	return f, nil
}

func (s *Salesforce) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "salesforce.user.deactivate":
		return s.user(ctx, p["user_id"])
	case "salesforce.permission_set.grant":
		f, err := s.user(ctx, p["user_id"])
		if err != nil {
			return nil, err
		}
		var set []struct {
			Label     string
			ModifyAll bool `json:"PermissionsModifyAllData"`
			ViewAll   bool `json:"PermissionsViewAllData"`
			Users     bool `json:"PermissionsManageUsers"`
		}
		if _, err := s.query(ctx, "SELECT Label, PermissionsModifyAllData, PermissionsViewAllData, PermissionsManageUsers FROM PermissionSet WHERE Id = '"+p["permission_set_id"]+"'", &set); err != nil {
			return nil, err
		}
		if len(set) != 1 || set[0].Label == "" {
			return nil, errors.New("there is no such permission set, or this key cannot see it")
		}
		yes := map[bool]string{true: "yes", false: "no"}
		f["Permission set"], f["Can see all data"], f["Can change all data"], f["Can manage users"] = set[0].Label, yes[set[0].ViewAll], yes[set[0].ModifyAll], yes[set[0].Users]
		return f, nil
	case "salesforce.record.delete":
		object := p["object"]
		name := salesforceNames[object]
		if name == "" {
			return nil, errors.New("this kind of record is not supported")
		}
		var r []map[string]any
		if _, err := s.query(ctx, "SELECT Id, "+name+", CreatedDate, Owner.Name FROM "+object+" WHERE Id = '"+p["record_id"]+"'", &r); err != nil {
			return nil, err
		}
		if len(r) != 1 {
			return nil, errors.New("there is no such record, or this key cannot see it")
		}
		f := map[string]string{}
		for label, at := range map[string]string{"Name": name, "Owner": "Owner.Name", "Created": "CreatedDate"} {
			v, err := lookup(r[0], at)
			if err != nil {
				return nil, err
			}
			f[label] = v
		}
		for _, x := range salesforceInside[object] {
			n, err := s.query(ctx, "SELECT COUNT() FROM "+x[1]+" WHERE "+x[2]+" = '"+p["record_id"]+"'", nil)
			if err != nil {
				return nil, err
			}
			f[x[0]] = fmt.Sprint(n)
		}
		return f, nil
	}
	return nil, errors.New("operation not supported")
}

func (s *Salesforce) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	at := salesforceData + "/sobjects/"
	switch op {
	case "salesforce.user.deactivate":
		if _, err := s.call(ctx, http.MethodPatch, at+"User/"+p["user_id"], map[string]bool{"IsActive": false}, nil); err != nil {
			return "", err
		}
		return "User deactivated", nil
	case "salesforce.permission_set.grant":
		var v struct{ Success bool }
		if _, err := s.call(ctx, http.MethodPost, at+"PermissionSetAssignment", map[string]string{"AssigneeId": p["user_id"], "PermissionSetId": p["permission_set_id"]}, &v); err != nil {
			return "", err
		}
		if !v.Success {
			return "", fmt.Errorf("%w: Salesforce did not confirm the change", errUnknown)
		}
		return "Permission set granted", nil
	case "salesforce.record.delete":
		if salesforceNames[p["object"]] == "" {
			return "", errors.New("this kind of record is not supported")
		}
		if _, err := s.call(ctx, http.MethodDelete, at+p["object"]+"/"+p["record_id"], nil, nil); err != nil {
			return "", err
		}
		return "Record deleted", nil
	}
	return "", errors.New("operation not supported")
}
