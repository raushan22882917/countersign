package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// oauthKey is one line, ID:SECRET:REFRESH, that connect.sh writes.
var oauthKey = regexp.MustCompile(`^([A-Za-z0-9._-]{8,200}):([A-Za-z0-9._-]{8,200}):([A-Za-z0-9._~+/=-]{8,})$`)

func newBooks(name, base string, c AccountCfg) (*client, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return newClient(name, base, c.TokenFile, map[string]string{"Accept": "application/json"}), nil
}

func unreadable(name string) error {
	return errors.New(name + " sent an answer that could not be read")
}

func notConfirmed(name string) error {
	return fmt.Errorf("%w: %s did not confirm the change", errUnknown, name)
}

// Zoho works on the invoices of one Zoho Books organisation.
type Zoho struct {
	*client
	org string
}

var zohoScope = regexp.MustCompile(`^(com|eu|in|com\.au|jp):([0-9]{5,20})$`)

func newZoho(c AccountCfg) (*Zoho, error) {
	m := zohoScope.FindStringSubmatch(c.Scope)
	if m == nil {
		return nil, errors.New("scope is not valid")
	}
	h, err := newBooks("Zoho", "https://www.zohoapis."+m[1]+"/books/v3", c)
	if err != nil {
		return nil, err
	}
	h.scheme = "Zoho-oauthtoken"
	kept := &signIn{}
	h.auth = func(ctx context.Context, key string) (string, error) {
		k := oauthKey.FindStringSubmatch(key)
		if k == nil {
			return "", errors.New("the Zoho key file is damaged")
		}
		return kept.get(key, func() (string, int, error) {
			return fetchToken(ctx, h.http, "Zoho", "https://accounts.zoho."+m[1]+"/oauth/v2/token",
				url.Values{"grant_type": {"refresh_token"}, "client_id": {k[1]}, "client_secret": {k[2]}, "refresh_token": {k[3]}})
		})
	}
	return &Zoho{h, m[2]}, nil
}

func (z *Zoho) at(path string) string { return "/invoices" + path + "?organization_id=" + z.org }

func (z *Zoho) Check(ctx context.Context) error {
	_, err := z.call(ctx, http.MethodGet, z.at("")+"&per_page=1", nil, nil)
	return err
}

func (z *Zoho) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if op != "zohobooks.invoice.void" && op != "zohobooks.invoice.delete" {
		return nil, errors.New("operation not supported")
	}
	var v struct {
		Invoice struct {
			ID       string      `json:"invoice_id"`
			Number   string      `json:"invoice_number"`
			Customer string      `json:"customer_name"`
			Currency string      `json:"currency_code"`
			Paid     json.Number `json:"payment_made"`
			Date     string
			Status   string
			Total    json.Number
		}
	}
	if _, err := z.call(ctx, http.MethodGet, z.at("/"+p["invoice"]), nil, &v); err != nil {
		return nil, err
	}
	i := v.Invoice
	if i.ID != p["invoice"] || i.Status == "" || i.Total == "" {
		return nil, unreadable("Zoho")
	}
	if op == "zohobooks.invoice.void" && i.Status == "void" {
		return nil, errors.New("this invoice is already void")
	}
	if n, _ := i.Paid.Float64(); n != 0 && op == "zohobooks.invoice.delete" {
		return nil, errors.New("this invoice has payments, so Zoho will not delete it")
	}
	return map[string]string{"Invoice": orNone(i.Number), "Customer": orNone(i.Customer), "Date": orNone(i.Date), "Status": i.Status,
		"Total": i.Total.String() + " " + i.Currency, "Already paid": orZero(i.Paid) + " " + i.Currency}, nil
}

func orZero(n json.Number) string {
	if n == "" {
		return "0"
	}
	return n.String()
}

func (z *Zoho) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	method, at, done := http.MethodPost, z.at("/"+p["invoice"]+"/status/void"), "Invoice voided"
	switch op {
	case "zohobooks.invoice.void":
	case "zohobooks.invoice.delete":
		method, at, done = http.MethodDelete, z.at("/"+p["invoice"]), "Invoice deleted"
	default:
		return "", errors.New("operation not supported")
	}
	var out struct{ Code *int }
	if _, err := z.call(ctx, method, at, nil, &out); err != nil {
		return "", err
	}
	if out.Code == nil || *out.Code != 0 {
		return "", notConfirmed("Zoho")
	}
	return done, nil
}

// Xero works on the invoices of the one organisation its app belongs to.
type Xero struct{ *client }

var xeroKey = regexp.MustCompile(`^([A-Za-z0-9]{16,100}):([A-Za-z0-9_-]{16,200})$`)

func newXero(c AccountCfg) (*Xero, error) {
	h, err := newBooks("Xero", "https://api.xero.com/api.xro/2.0", c)
	if err != nil {
		return nil, err
	}
	kept := &signIn{}
	h.auth = func(ctx context.Context, key string) (string, error) {
		k := xeroKey.FindStringSubmatch(key)
		if k == nil {
			return "", errors.New("the Xero key file is damaged")
		}
		return kept.get(key, func() (string, int, error) {
			at := url.URL{Scheme: "https", User: url.UserPassword(k[1], k[2]), Host: "identity.xero.com", Path: "/connect/token"}
			return fetchToken(ctx, h.http, "Xero", at.String(), url.Values{"grant_type": {"client_credentials"}, "scope": {"accounting.invoices"}})
		})
	}
	return &Xero{h}, nil
}

func (x *Xero) Check(ctx context.Context) error {
	_, err := x.call(ctx, http.MethodGet, "/Invoices?page=1&pageSize=1", nil, nil)
	return err
}

type xeroInvoices struct {
	Invoices []struct {
		InvoiceID, InvoiceNumber, Type, Status, CurrencyCode, DateString string
		Total, AmountPaid, AmountCredited                                json.Number
		Contact                                                          struct{ Name string }
	}
}

func (x *Xero) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if op != "xero.invoice.void" {
		return nil, errors.New("operation not supported")
	}
	var v xeroInvoices
	if _, err := x.call(ctx, http.MethodGet, "/Invoices/"+p["invoice"], nil, &v); err != nil {
		return nil, err
	}
	if len(v.Invoices) != 1 || !strings.EqualFold(v.Invoices[0].InvoiceID, p["invoice"]) || v.Invoices[0].Total == "" {
		return nil, unreadable("Xero")
	}
	i := v.Invoices[0]
	if i.Status != "AUTHORISED" {
		return nil, fmt.Errorf("only approved, unpaid invoices can be voided (%s)", orNone(i.Status))
	}
	paid, _ := i.AmountPaid.Float64()
	credited, _ := i.AmountCredited.Float64()
	if paid != 0 || credited != 0 {
		return nil, errors.New("this invoice has payments or credits. Remove them first")
	}
	kind := map[string]string{"ACCREC": "sales invoice", "ACCPAY": "bill to pay"}[i.Type]
	date, _, _ := strings.Cut(i.DateString, "T")
	return map[string]string{"Invoice": orNone(i.InvoiceNumber), "Kind": orNone(kind), "Contact": orNone(i.Contact.Name), "Date": orNone(date), "Total": i.Total.String() + " " + i.CurrencyCode}, nil
}

func (x *Xero) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	if op != "xero.invoice.void" {
		return "", errors.New("operation not supported")
	}
	var out xeroInvoices
	if _, err := x.call(ctx, http.MethodPost, "/Invoices/"+p["invoice"], map[string]string{"InvoiceID": p["invoice"], "Status": "VOIDED"}, &out); err != nil {
		return "", err
	}
	if len(out.Invoices) != 1 || out.Invoices[0].Status != "VOIDED" {
		return "", notConfirmed("Xero")
	}
	return "Invoice voided", nil
}

// QuickBooks works on the invoices of one company.
type QuickBooks struct {
	*client
	live bool
}

var quickbooksScope = regexp.MustCompile(`^(sandbox|live):([0-9]{5,25})$`)

func newQuickBooks(c AccountCfg, dir string) (*QuickBooks, error) {
	m := quickbooksScope.FindStringSubmatch(c.Scope)
	if m == nil {
		return nil, errors.New("scope is not valid")
	}
	host := map[string]string{"live": "quickbooks.api.intuit.com", "sandbox": "sandbox-quickbooks.api.intuit.com"}[m[1]]
	h, err := newBooks("QuickBooks", "https://"+host+"/v3/company/"+m[2], c)
	if err != nil {
		return nil, err
	}
	h.auth = rotating(h.http, dir, "QuickBooks", "https://oauth.platform.intuit.com/oauth2/v1/tokens/bearer")
	return &QuickBooks{h, m[1] == "live"}, nil
}

func (q *QuickBooks) Check(ctx context.Context) error {
	_, err := q.call(ctx, http.MethodGet, "/query?query="+url.QueryEscape("select Id from Invoice maxresults 1"), nil, nil)
	return err
}

type quickbooksInvoice struct {
	Invoice struct {
		ID, SyncToken, DocNumber, TxnDate, PrivateNote string
		TotalAmt, Balance                              json.Number
		CustomerRef                                    struct{ Name string }
		CurrencyRef                                    struct{ Value string }
	}
}

func (q *QuickBooks) invoice(ctx context.Context, op string, p map[string]string) (v quickbooksInvoice, err error) {
	if op != "quickbooks.invoice.void" && op != "quickbooks.invoice.delete" {
		return v, errors.New("operation not supported")
	}
	if _, err = q.call(ctx, http.MethodGet, "/invoice/"+p["invoice"], nil, &v); err != nil {
		return
	}
	i := v.Invoice
	if i.ID != p["invoice"] || i.SyncToken == "" || i.TotalAmt == "" {
		return v, unreadable("QuickBooks")
	}
	if n, _ := i.TotalAmt.Float64(); op == "quickbooks.invoice.void" && n == 0 {
		return v, errors.New("this invoice is already void or has no amount")
	}
	return
}

func (q *QuickBooks) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	v, err := q.invoice(ctx, op, p)
	if err != nil {
		return nil, err
	}
	i := v.Invoice
	company := map[bool]string{true: "Live, real books", false: "Sandbox, a practice company"}[q.live]
	// The version changes with every edit, so an approval covers only what was shown.
	return map[string]string{"Invoice": orNone(i.DocNumber), "Customer": orNone(i.CustomerRef.Name), "Date": orNone(i.TxnDate), "Version": i.SyncToken,
		"Total": strings.TrimSpace(i.TotalAmt.String() + " " + i.CurrencyRef.Value), "Still to pay": strings.TrimSpace(orZero(i.Balance) + " " + i.CurrencyRef.Value), "Company": company}, nil
}

func (q *QuickBooks) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	v, err := q.invoice(ctx, op, p)
	if err != nil {
		return "", err
	}
	what, done := "void", "Invoice voided"
	if op == "quickbooks.invoice.delete" {
		what, done = "delete", "Invoice deleted"
	}
	var out quickbooksInvoice
	// QuickBooks refuses this if the invoice changed since it was read.
	if _, err := q.call(ctx, http.MethodPost, "/invoice?operation="+what, map[string]string{"Id": p["invoice"], "SyncToken": v.Invoice.SyncToken}, &out); err != nil {
		return "", err
	}
	if out.Invoice.ID != p["invoice"] {
		return "", notConfirmed("QuickBooks")
	}
	if n, bad := out.Invoice.TotalAmt.Float64(); what == "void" && (bad != nil || n != 0) {
		return "", notConfirmed("QuickBooks")
	}
	return done, nil
}

// Canva acts as the person who agreed to it, on what that person can delete.
type Canva struct{ *client }

func newCanva(c AccountCfg, dir string) (*Canva, error) {
	h, err := newBooks("Canva", "https://api.canva.com/rest/v1", c)
	if err != nil {
		return nil, err
	}
	h.auth = rotating(h.http, dir, "Canva", "https://api.canva.com/rest/v1/oauth/token")
	return &Canva{h}, nil
}

func (c *Canva) Check(ctx context.Context) error {
	_, err := c.call(ctx, http.MethodGet, "/designs?limit=1", nil, nil)
	return err
}

func (c *Canva) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	day := func(at int64) string { return time.Unix(at, 0).UTC().Format("2006-01-02") }
	switch op {
	case "canva.design.delete":
		var v struct {
			Design struct {
				ID, Title string
				Created   int64 `json:"created_at"`
				Pages     int   `json:"page_count"`
			}
		}
		if _, err := c.call(ctx, http.MethodGet, "/designs/"+p["design"], nil, &v); err != nil {
			return nil, err
		}
		if v.Design.ID != p["design"] {
			return nil, unreadable("Canva")
		}
		return map[string]string{"Title": orNone(v.Design.Title), "Pages": strconv.Itoa(v.Design.Pages), "Created": day(v.Design.Created)}, nil
	case "canva.folder.delete":
		var v struct {
			Folder struct {
				ID, Name string
				Created  int64 `json:"created_at"`
			}
		}
		if _, err := c.call(ctx, http.MethodGet, "/folders/"+p["folder"], nil, &v); err != nil {
			return nil, err
		}
		var in struct {
			Items *[]struct {
				Type   string
				Design struct{ Title string }
				Folder struct{ Name string }
			}
			Continuation string
		}
		if _, err := c.call(ctx, http.MethodGet, "/folders/"+p["folder"]+"/items", nil, &in); err != nil {
			return nil, err
		}
		if v.Folder.ID != p["folder"] || in.Items == nil {
			return nil, unreadable("Canva")
		}
		names := []string{}
		for _, i := range *in.Items {
			n := i.Design.Title + i.Folder.Name
			if n == "" {
				n = "untitled " + i.Type
			}
			names = append(names, n)
		}
		return map[string]string{"Name": orNone(v.Folder.Name), "Created": day(v.Folder.Created), "Contains": summary(names, in.Continuation != "")}, nil
	}
	return nil, errors.New("operation not supported")
}

func (c *Canva) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	at, done := "/designs/"+p["design"], "Design moved to the trash"
	switch op {
	case "canva.design.delete":
	case "canva.folder.delete":
		at, done = "/folders/"+p["folder"], "Folder deleted"
	default:
		return "", errors.New("operation not supported")
	}
	if _, err := c.call(ctx, http.MethodDelete, at, nil, nil); err != nil {
		return "", err
	}
	return done, nil
}

// DockerHub manages one organisation, or one person's own repositories.
type DockerHub struct {
	*client
	org string
}

var dockerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,38}$`)

func newDockerHub(c AccountCfg) (*DockerHub, error) {
	if !dockerName.MatchString(c.Scope) {
		return nil, errors.New("scope is not valid")
	}
	h, err := newBooks("Docker Hub", "https://hub.docker.com/v2", c)
	if err != nil {
		return nil, err
	}
	kept := &signIn{}
	h.auth = func(ctx context.Context, key string) (string, error) {
		return kept.get(key, func() (string, int, error) {
			b, _ := json.Marshal(map[string]string{"identifier": c.Scope, "secret": key})
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://hub.docker.com/v2/auth/token", strings.NewReader(string(b)))
			if err != nil {
				return "", 0, err
			}
			req.Header.Set("Content-Type", "application/json")
			t, err := askToken(h.http, "Docker Hub", req)
			// Docker does not say how long the token lasts, so it is kept for three minutes.
			return t.Token, 300, err
		})
	}
	return &DockerHub{h, c.Scope}, nil
}

func (d *DockerHub) Check(ctx context.Context) error {
	_, err := d.call(ctx, http.MethodGet, "/namespaces/"+d.org+"/repositories?page_size=1", nil, nil)
	return err
}

func (d *DockerHub) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	switch op {
	case "dockerhub.repository.delete":
		var v struct {
			Name, Namespace string
			Description     string
			Private         *bool  `json:"is_private"`
			Created         string `json:"date_registered"`
		}
		if _, err := d.call(ctx, http.MethodGet, "/namespaces/"+d.org+"/repositories/"+url.PathEscape(p["repository"]), nil, &v); err != nil {
			return nil, err
		}
		if v.Name != p["repository"] || v.Namespace != d.org || v.Private == nil {
			return nil, unreadable("Docker Hub")
		}
		return map[string]string{"Repository": d.org + "/" + v.Name, "Description": orNone(v.Description), "Visible to": map[bool]string{true: "members only", false: "everyone"}[*v.Private], "Created": orNone(v.Created)}, nil
	case "dockerhub.member.remove", "dockerhub.member.make_owner":
		var v struct {
			Results []struct {
				Username, Email, Role string
				Name                  string `json:"full_name"`
				Groups                []string
			}
		}
		if _, err := d.call(ctx, http.MethodGet, "/orgs/"+d.org+"/members?page_size=100&search="+url.QueryEscape(p["username"]), nil, &v); err != nil {
			return nil, err
		}
		for _, m := range v.Results {
			if m.Username != p["username"] {
				continue
			}
			if op == "dockerhub.member.make_owner" && strings.EqualFold(m.Role, "owner") {
				return nil, errors.New("this person is already an owner")
			}
			return map[string]string{"Organisation": d.org, "Name": orNone(m.Name), "Email": orNone(m.Email), "Role now": orNone(m.Role), "Teams": orNone(strings.Join(m.Groups, ", "))}, nil
		}
		return nil, errors.New("this person is not a member")
	}
	return nil, errors.New("operation not supported")
}

func (d *DockerHub) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	member := "/orgs/" + d.org + "/members/" + url.PathEscape(p["username"])
	switch op {
	case "dockerhub.repository.delete":
		if _, err := d.call(ctx, http.MethodDelete, "/namespaces/"+d.org+"/repositories/"+url.PathEscape(p["repository"]), nil, nil); err != nil {
			return "", err
		}
		return "Repository deleted", nil
	case "dockerhub.member.remove":
		if _, err := d.call(ctx, http.MethodDelete, member, nil, nil); err != nil {
			return "", err
		}
		return "Member removed", nil
	case "dockerhub.member.make_owner":
		var out struct{ Role string }
		if _, err := d.call(ctx, http.MethodPut, member, map[string]string{"role": "owner"}, &out); err != nil {
			return "", err
		}
		if !strings.EqualFold(out.Role, "owner") {
			return "", notConfirmed("Docker Hub")
		}
		return "Member is now an owner", nil
	}
	return "", errors.New("operation not supported")
}

func basicAuth(id, secret string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(id+":"+secret))
}
