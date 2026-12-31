package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// service describes a provider whose operations are one read and one change.
// {name} in a path is a parameter; {scope} is the account's configured scope.
type service struct {
	title, base string
	scope       *regexp.Regexp // the account must name a scope that matches
	only        string         // the parameter that must equal the scope
	check       []string       // reads that prove the key works
	headers     map[string]string
	any         bool // one working read is enough, because not everyone uses every part
	auth        func(*http.Client) func(context.Context, string) (string, error)
	ops         map[string]restOp
}

type restOp struct {
	read         string
	only         string // a parameter of this operation that must equal the scope
	one          bool   // read is a search that must find exactly one item; {id} is then its ID
	facts        []fact
	contents     string // a list of what the target holds, shown as one more fact
	method, path string // path is read's if empty
	body         any    // {name} works in the values of a map of strings
	confirm      string // must be in the answer, or the outcome is unknown
	done         string
}

// fact is shown to approvers and must be unchanged when the operation runs.
// The first fact of each operation has to be present.
type fact struct{ label, at string }

var services = map[string]service{
	"digitalocean": {title: "DigitalOcean", base: "https://api.digitalocean.com", check: []string{"/v2/droplets?per_page=1", "/v2/databases"}, ops: map[string]restOp{
		"digitalocean.droplet.shutdown": {read: "/v2/droplets/{droplet_id}", facts: droplet, method: "POST", path: "/v2/droplets/{droplet_id}/actions", body: map[string]string{"type": "shutdown"},
			done: "Shutdown requested. DigitalOcean does not confirm that it finished"},
		"digitalocean.droplet.delete": {read: "/v2/droplets/{droplet_id}", facts: droplet, method: "DELETE", done: "Droplet deleted"},
		"digitalocean.database.delete": {read: "/v2/databases/{database_id}", method: "DELETE", done: "Database cluster deleted",
			facts: []fact{{"Name", "database.name"}, {"Engine", "database.engine"}, {"Version", "database.version"}, {"Region", "database.region"}, {"Created", "database.created_at"}}},
	}},
	"vercel": {title: "Vercel", base: "https://api.vercel.com", check: []string{"/v9/projects?limit=1"}, ops: map[string]restOp{
		"vercel.project.pause":  {read: "/v9/projects/{project_id}", facts: vercelProject, method: "POST", path: "/v1/projects/{project_id}/pause", done: "Project paused"},
		"vercel.project.delete": {read: "/v9/projects/{project_id}", facts: vercelProject, method: "DELETE", done: "Project deleted"},
	}},
	"supabase": {title: "Supabase", base: "https://api.supabase.com", scope: regexp.MustCompile(`^[a-z]{20}$`), only: "ref", check: []string{"/v1/projects/{scope}"}, ops: map[string]restOp{
		"supabase.project.delete": {read: "/v1/projects/{ref}", method: "DELETE", done: "Project deleted",
			facts: []fact{{"Name", "name"}, {"Organisation", "organization_slug"}, {"Region", "region"}, {"Status", "status"}, {"Created", "created_at"}}},
	}},
	"render": {title: "Render", base: "https://api.render.com/v1", check: []string{"/services?limit=1"}, ops: map[string]restOp{
		"render.service.suspend": {read: "/services/{service_id}", facts: renderService, method: "POST", path: "/services/{service_id}/suspend", done: "Render accepted the suspension"},
		"render.service.delete":  {read: "/services/{service_id}", facts: renderService, method: "DELETE", done: "Service deleted"},
		"render.postgres.delete": {read: "/postgres/{postgres_id}", method: "DELETE", done: "Database deleted",
			facts: []fact{{"Name", "name"}, {"Workspace", "owner.name"}, {"Plan", "plan"}, {"Region", "region"}, {"Version", "version"}, {"Created", "createdAt"}}},
	}},
	// Google and Azure finish these in the background, so an answer means "accepted".
	"googlecloud": {title: "Google Cloud", scope: googleProject, auth: googleAuth, any: true, check: []string{gce + "/aggregated/instances?maxResults=1", gsql + "?maxResults=1"}, ops: map[string]restOp{
		"googlecloud.vm.stop":   {read: gce + "/zones/{zone}/instances/{instance}", facts: googleVM, method: "POST", path: gce + "/zones/{zone}/instances/{instance}/stop", confirm: "name", done: "Google accepted the request to stop the VM"},
		"googlecloud.vm.delete": {read: gce + "/zones/{zone}/instances/{instance}", facts: googleVM, method: "DELETE", confirm: "name", done: "Google accepted the deletion"},
		"googlecloud.sql.delete": {read: gsql + "/{instance}", method: "DELETE", confirm: "name", done: "Google accepted the deletion",
			facts: []fact{{"Name", "name"}, {"Engine", "databaseVersion"}, {"Region", "region"}, {"Size", "settings.tier"}, {"State", "state"}, {"Delete protection", "settings.deletionProtectionEnabled"}, {"Keeps backups", "settings.retainBackupsOnDelete"}, {"Created", "createTime"}}},
	}},
	"firebase": {title: "Firebase", scope: googleProject, auth: googleAuth, any: true, check: []string{firestore, hosting + "projects/{scope}/sites?pageSize=1"}, ops: map[string]restOp{
		"firebase.hosting.disable": {read: hosting + "projects/{scope}/sites/{site}", method: "POST", path: hosting + "sites/{site}/releases", body: map[string]string{"type": "SITE_DISABLE"}, confirm: "name", done: "Site turned off",
			facts: []fact{{"Address", "defaultUrl"}, {"Site", "name"}}},
		"firebase.firestore.delete": {read: firestore + "/{database}", method: "DELETE", confirm: "name", done: "Google accepted the deletion",
			facts: []fact{{"Name", "name"}, {"Type", "type"}, {"Location", "locationId"}, {"Delete protection", "deleteProtectionState"}, {"Database ID", "uid"}, {"Created", "createTime"}}},
	}},
	"azure": {title: "Azure", base: "https://management.azure.com/subscriptions/{scope}", scope: regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`), auth: azureAuth, check: []string{"/resourcegroups?$top=1&api-version=2021-04-01"}, ops: map[string]restOp{
		"azure.vm.deallocate": {read: azureVMPath + azureVMVersion, facts: azureVM, method: "POST", path: azureVMPath + "/deallocate" + azureVMVersion, done: "Azure accepted the request to stop the VM"},
		"azure.vm.delete":     {read: azureVMPath + azureVMVersion, facts: azureVM, method: "DELETE", done: "Azure accepted the deletion"},
		"azure.resource_group.delete": {read: "/resourcegroups/{resource_group}?api-version=2021-04-01", contents: "/resourceGroups/{resource_group}/resources?api-version=2021-04-01", method: "DELETE", done: "Azure accepted the deletion",
			facts: []fact{{"Name", "name"}, {"Location", "location"}}},
	}},
	"gitlab": {title: "GitLab", base: "https://gitlab.com/api/v4", scope: regexp.MustCompile(`^[1-9][0-9]{0,14}$`), only: "project_id", check: []string{"/projects/{scope}", "/projects/{scope}/protected_branches?per_page=1"}, ops: map[string]restOp{
		"gitlab.project.archive": {read: "/projects/{project_id}", facts: gitlabProject, method: "POST", path: "/projects/{project_id}/archive", confirm: "id", done: "Project archived"},
		"gitlab.project.delete":  {read: "/projects/{project_id}", facts: gitlabProject, method: "DELETE", done: "GitLab accepted the deletion"},
		"gitlab.branch.unprotect": {read: "/projects/{project_id}/protected_branches/{branch}", method: "DELETE", done: "Protection removed",
			facts: []fact{{"Protected branch", "name"}, {"Force push allowed", "allow_force_push"}, {"Code owners must approve", "code_owner_approval_required"}}},
	}},
	// A Netlify key reaches the whole account, so each connection names one site.
	"netlify": {title: "Netlify", base: "https://api.netlify.com/api/v1", scope: regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`), only: "site_id", check: []string{"/sites/{scope}"}, ops: map[string]restOp{
		"netlify.site.disable": {read: "/sites/{site_id}", facts: netlifySite, method: "PUT", path: "/sites/{site_id}/disable?reason=Approved%20in%20Worlo", done: "Site turned off"},
		"netlify.site.delete":  {read: "/sites/{site_id}", facts: netlifySite, method: "DELETE", done: "Site deleted"},
	}},
	"heroku": {title: "Heroku", base: "https://api.heroku.com", headers: map[string]string{"Accept": "application/vnd.heroku+json; version=3"}, check: []string{"/apps"}, ops: map[string]restOp{
		"heroku.app.maintenance": {read: "/apps/{app}", facts: herokuApp, method: "PATCH", body: map[string]bool{"maintenance": true}, confirm: "id", done: "Maintenance mode is on"},
		"heroku.app.delete":      {read: "/apps/{app}", facts: herokuApp, contents: "/apps/{app}/addons", method: "DELETE", confirm: "id", done: "App deleted"},
	}},
	"hubspot": {title: "HubSpot", base: "https://api.hubapi.com", check: []string{"/crm/objects/2026-03/contacts?limit=1"}, ops: map[string]restOp{
		"hubspot.contact.delete": {read: "/crm/objects/2026-03/contacts/{contact_id}?properties=email,firstname,lastname,company", facts: hubspotContact, method: "DELETE", path: "/crm/objects/2026-03/contacts/{contact_id}", done: "Contact deleted"},
		"hubspot.company.delete": {read: "/crm/objects/2026-03/companies/{company_id}?properties=name,domain", facts: hubspotCompany, method: "DELETE", path: "/crm/objects/2026-03/companies/{company_id}", done: "Company deleted"},
		"hubspot.deal.delete":    {read: "/crm/objects/2026-03/deals/{deal_id}?properties=dealname,amount,dealstage", facts: hubspotDeal, method: "DELETE", path: "/crm/objects/2026-03/deals/{deal_id}", done: "Deal deleted"},
		"hubspot.contact.erase": {read: "/crm/objects/2026-03/contacts/{contact_id}?properties=email,firstname,lastname,company", facts: hubspotContact, method: "POST", path: "/crm/objects/2026-03/contacts/gdpr-delete",
			body: map[string]string{"objectId": "{contact_id}"}, done: "Contact erased"},
	}},
	"cloudflare": {title: "Cloudflare", base: "https://api.cloudflare.com/client/v4", scope: regexp.MustCompile(`^[0-9a-f]{32}$`), check: []string{"/zones/{scope}/dns_records?per_page=1"}, ops: map[string]restOp{
		"cloudflare.dns_record.delete": {read: "/zones/{scope}/dns_records?type={type}&name.exact={name}&per_page=5", one: true, method: "DELETE", path: "/zones/{scope}/dns_records/{id}", confirm: "result.id", done: "DNS record deleted",
			facts: []fact{{"Name", "name"}, {"Type", "type"}, {"Points to", "content"}, {"Priority", "priority"}, {"Proxied", "proxied"}, {"TTL", "ttl"}, {"Record ID", "id"}}},
		"cloudflare.zone.delete": {read: "/zones/{zone_id}", only: "zone_id", method: "DELETE", confirm: "result.id", done: "Domain removed from Cloudflare",
			facts: []fact{{"Domain", "result.name"}, {"Status", "result.status"}, {"Account", "result.account.name"}, {"Added", "result.created_on"}}},
	}},
}

const (
	gce            = "https://compute.googleapis.com/compute/v1/projects/{scope}"
	gsql           = "https://sqladmin.googleapis.com/v1/projects/{scope}/instances"
	firestore      = "https://firestore.googleapis.com/v1/projects/{scope}/databases"
	hosting        = "https://firebasehosting.googleapis.com/v1beta1/"
	azureVMPath    = "/resourceGroups/{resource_group}/providers/Microsoft.Compute/virtualMachines/{vm}"
	azureVMVersion = "?api-version=2026-04-01"
)

var (
	googleProject  = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	googleVM       = []fact{{"Name", "name"}, {"VM ID", "id"}, {"Status", "status"}, {"Size", "machineType"}, {"Delete protection", "deletionProtection"}, {"Created", "creationTimestamp"}}
	azureVM        = []fact{{"Name", "name"}, {"VM ID", "properties.vmId"}, {"Location", "location"}, {"Size", "properties.hardwareProfile.vmSize"}, {"Created", "properties.timeCreated"}}
	gitlabProject  = []fact{{"Project", "path_with_namespace"}, {"Visibility", "visibility"}, {"Archived", "archived"}, {"Set to be deleted on", "marked_for_deletion_on"}, {"Created", "created_at"}}
	netlifySite    = []fact{{"Name", "name"}, {"Address", "ssl_url"}, {"Own domain", "custom_domain"}, {"State", "state"}, {"Created", "created_at"}}
	herokuApp      = []fact{{"Name", "name"}, {"App ID", "id"}, {"Team", "team.name"}, {"Region", "region.name"}, {"Address", "web_url"}, {"Maintenance mode", "maintenance"}, {"Created", "created_at"}}
	hubspotContact = []fact{{"Record ID", "id"}, {"Email", "properties.email"}, {"First name", "properties.firstname"}, {"Last name", "properties.lastname"}, {"Company", "properties.company"}, {"Created", "createdAt"}}
	hubspotCompany = []fact{{"Record ID", "id"}, {"Name", "properties.name"}, {"Domain", "properties.domain"}, {"Created", "createdAt"}}
	hubspotDeal    = []fact{{"Record ID", "id"}, {"Name", "properties.dealname"}, {"Amount", "properties.amount"}, {"Stage", "properties.dealstage"}, {"Created", "createdAt"}}
	droplet        = []fact{{"Name", "droplet.name"}, {"Status", "droplet.status"}, {"Region", "droplet.region.slug"}, {"Size", "droplet.size_slug"}, {"Created", "droplet.created_at"}}
	vercelProject  = []fact{{"Name", "name"}, {"Owner ID", "accountId"}, {"Framework", "framework"}, {"Paused", "paused"}}
	renderService  = []fact{{"Name", "name"}, {"Kind", "type"}, {"Suspended", "suspended"}, {"Workspace ID", "ownerId"}, {"Source", "repo"}, {"Created", "createdAt"}}
)

type REST struct {
	*client
	s     service
	scope string
}

func newREST(s service, c AccountCfg) (*REST, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	if s.scope == nil && c.Scope != "" || s.scope != nil && !s.scope.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	r := &REST{newClient(s.title, strings.ReplaceAll(s.base, "{scope}", c.Scope), c.TokenFile, map[string]string{"Accept": "application/json"}), s, c.Scope}
	for k, v := range s.headers {
		r.headers[k] = v
	}
	if s.auth != nil {
		r.auth = s.auth(r.http)
	}
	return r, nil
}

func (r *REST) fill(path string, p map[string]string) string {
	path = strings.ReplaceAll(path, "{scope}", url.PathEscape(r.scope))
	for k, v := range p {
		path = strings.ReplaceAll(path, "{"+k+"}", url.PathEscape(v))
	}
	return path
}

func (r *REST) op(name string, p map[string]string) (restOp, error) {
	o, ok := r.s.ops[name]
	if !ok {
		return o, errors.New("operation not supported")
	}
	if r.s.only != "" && p[r.s.only] != r.scope {
		return o, fmt.Errorf("%s is not connected to this account", p[r.s.only])
	}
	if o.only != "" && p[o.only] != r.scope {
		return o, fmt.Errorf("%s is not connected to this account", p[o.only])
	}
	return o, nil
}

func (r *REST) Check(ctx context.Context) error {
	var first error
	for _, p := range r.s.check {
		_, err := r.call(ctx, http.MethodGet, r.fill(p, nil), nil, nil)
		if err == nil && r.s.any {
			return nil
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *REST) get(ctx context.Context, o restOp, p map[string]string) (v any, err error) {
	if _, err = r.call(ctx, http.MethodGet, r.fill(o.read, p), nil, &v); err != nil || !o.one {
		return v, err
	}
	m, _ := v.(map[string]any)
	list, ok := m["result"].([]any)
	switch {
	case !ok:
		return nil, errors.New(r.name + " sent an answer that could not be read")
	case len(list) == 0:
		return nil, errors.New("nothing matches")
	case len(list) > 1:
		return nil, errors.New("more than one item matches, so it is not clear which one is meant")
	}
	// Never trust that the provider applied the search.
	for k, want := range p {
		if got, err := lookup(list[0], k); err != nil || !strings.EqualFold(got, want) {
			return nil, errors.New(r.name + " returned a different item")
		}
	}
	return list[0], nil
}

func (r *REST) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	o, err := r.op(op, p)
	if err != nil {
		return nil, err
	}
	v, err := r.get(ctx, o, p)
	if err != nil {
		return nil, err
	}
	f := map[string]string{}
	for i, x := range o.facts {
		s, err := lookup(v, x.at)
		if err != nil || i == 0 && s == "none" {
			return nil, errors.New(r.name + " sent an answer that could not be read")
		}
		f[x.label] = s
	}
	if o.contents != "" {
		if f["Contains"], err = r.contents(ctx, r.fill(o.contents, p)); err != nil {
			return nil, err
		}
	}
	return f, nil
}

func (r *REST) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	o, err := r.op(op, p)
	if err != nil {
		return "", err
	}
	path := o.path
	if path == "" {
		path = o.read
	}
	if o.one {
		item, err := r.get(ctx, o, p)
		if err != nil {
			return "", err
		}
		id, err := lookup(item, "id")
		if err != nil || id == "none" {
			return "", errors.New(r.name + " sent an answer that could not be read")
		}
		path = strings.ReplaceAll(path, "{id}", url.PathEscape(id))
	}
	var v any
	var out any
	if o.confirm != "" {
		out = &v
	}
	body := o.body
	if m, ok := body.(map[string]string); ok {
		filled := map[string]string{}
		for k, v := range m {
			if strings.HasPrefix(v, "{") {
				v = p[strings.Trim(v, "{}")]
			}
			filled[k] = v
		}
		body = filled
	}
	if _, err := r.call(ctx, o.method, r.fill(path, p), body, out); err != nil {
		return "", err
	}
	if o.confirm != "" {
		if s, err := lookup(v, o.confirm); err != nil || s == "none" {
			return "", fmt.Errorf("%w: %s did not confirm the change", errUnknown, r.name)
		}
	}
	return o.done, nil
}

// contents names what would go with the target.
func (r *REST) contents(ctx context.Context, path string) (string, error) {
	type item struct {
		Name, Type string
		Service    struct{ Name string } `json:"addon_service"` // Heroku
	}
	var raw json.RawMessage
	status, err := r.call(ctx, http.MethodGet, path, nil, &raw)
	if err != nil {
		return "", err
	}
	var v struct {
		Value    *[]item
		NextLink string
	}
	if len(raw) > 0 && raw[0] == '[' {
		err = json.Unmarshal(raw, &v.Value)
	} else {
		err = json.Unmarshal(raw, &v)
	}
	if err != nil || v.Value == nil {
		return "", errors.New(r.name + " sent an answer that could not be read")
	}
	names := []string{}
	for _, x := range *v.Value {
		names = append(names, x.Name+" ("+x.Type[strings.LastIndex(x.Type, "/")+1:]+x.Service.Name+")")
	}
	return summary(names, v.NextLink != "" || status == http.StatusPartialContent), nil
}

// summary counts the names and shows the first ones.
func summary(names []string, partial bool) string {
	slices.Sort(names)
	n, more := len(names), ""
	if partial {
		more = "more than "
	}
	if n == 0 {
		return "nothing this key can see"
	}
	if n > 15 {
		names = append(names[:15], fmt.Sprintf("and %d others", n-15))
	}
	return fmt.Sprintf("%s%d: %s", more, n, strings.Join(names, ", "))
}

// lookup reads a dotted path as text. A missing or null value is "none".
func lookup(v any, at string) (string, error) {
	for _, k := range strings.Split(at, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return "none", nil
		}
		v = m[k]
	}
	switch x := v.(type) {
	case nil:
		return "none", nil
	case string:
		if x == "" {
			return "none", nil
		}
		if strings.HasPrefix(x, "https://www.googleapis.com/compute/") {
			x = x[strings.LastIndex(x, "/")+1:] // a link to a machine type
		}
		return x, nil
	case bool:
		return map[bool]string{true: "yes", false: "no"}[x], nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	}
	return "", fmt.Errorf("%s is not a simple value", at)
}
