package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Razorpay refunds payments and cancels subscriptions. Its
// documentation describes no way to limit a key, so this file is all one is used for.
type Razorpay struct{ *client }

var razorpayKey = regexp.MustCompile(`^(rzp_(test|live)_[A-Za-z0-9]+):([A-Za-z0-9]+)$`)

func newRazorpay(base string, c AccountCfg) (*Razorpay, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	r := &Razorpay{newClient("Razorpay", base, c.TokenFile, map[string]string{"Accept": "application/json"})}
	r.scheme = "Basic"
	r.auth = func(_ context.Context, key string) (string, error) {
		if !razorpayKey.MatchString(key) {
			return "", errors.New("the Razorpay key file is damaged")
		}
		return base64.StdEncoding.EncodeToString([]byte(key)), nil
	}
	return r, nil
}

func (r *Razorpay) Check(ctx context.Context) error {
	_, err := r.call(ctx, http.MethodGet, "/v1/payments?count=1", nil, nil)
	return err
}

type razorpayPayment struct {
	ID, Status, Currency, Email, Method string
	Amount                              int64
	Refunded                            int64 `json:"amount_refunded"`
}

func (r *Razorpay) payment(ctx context.Context, p map[string]string) (v razorpayPayment, n int64, err error) {
	if _, err = r.call(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(p["payment"]), nil, &v); err != nil {
		return
	}
	if v.ID != p["payment"] || v.Currency == "" {
		return v, 0, errors.New("Razorpay sent an answer that could not be read")
	}
	if v.Status != "captured" {
		return v, 0, fmt.Errorf("this payment cannot be refunded (%s)", orNone(v.Status))
	}
	if n, err = units(p["amount"], strings.ToLower(v.Currency)); err != nil {
		return
	}
	if left := v.Amount - v.Refunded; n > left {
		return v, 0, fmt.Errorf("only %s of this payment is left to refund", money(left, strings.ToLower(v.Currency)))
	}
	return
}

func (r *Razorpay) live() (string, error) {
	key, err := r.key()
	if err != nil {
		return "", err
	}
	m := razorpayKey.FindStringSubmatch(key)
	if m == nil {
		return "", errors.New("the Razorpay key file is damaged")
	}
	return mode(m[2] == "live"), nil
}

type razorpaySubscription struct {
	ID, Status string
	Plan       string `json:"plan_id"`
	Customer   string `json:"customer_id"`
	End        int64  `json:"current_end"`
}

func (r *Razorpay) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	live, err := r.live()
	if err != nil {
		return nil, err
	}
	switch op {
	case "razorpay.payment.refund":
		v, n, err := r.payment(ctx, p)
		if err != nil {
			return nil, err
		}
		c := strings.ToLower(v.Currency)
		return map[string]string{"Refund": money(n, c), "Paid": money(v.Amount, c), "Already refunded": money(v.Refunded, c), "Customer": orNone(v.Email), "Paid by": orNone(v.Method), "Mode": live}, nil
	case "razorpay.subscription.cancel":
		var v razorpaySubscription
		if _, err := r.call(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(p["subscription"]), nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["subscription"] || v.Status == "" {
			return nil, errors.New("Razorpay sent an answer that could not be read")
		}
		if v.Status == "cancelled" || v.Status == "completed" || v.Status == "expired" {
			return nil, fmt.Errorf("this subscription has already ended (%s)", v.Status)
		}
		end := "none"
		if v.End > 0 {
			end = time.Unix(v.End, 0).UTC().Format("2006-01-02")
		}
		return map[string]string{"Status": v.Status, "Plan": orNone(v.Plan), "Customer": orNone(v.Customer), "Paid until": end, "Mode": live}, nil
	}
	return nil, errors.New("operation not supported")
}

func (r *Razorpay) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "razorpay.payment.refund":
		v, n, err := r.payment(ctx, p)
		if err != nil {
			return "", err
		}
		var out struct{ ID, Status string }
		if _, err := r.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(p["payment"])+"/refund", map[string]any{"amount": n, "speed": "normal"}, &out); err != nil {
			return "", err
		}
		if out.Status == "failed" {
			return "", errors.New("Razorpay could not make the refund")
		}
		if out.ID == "" {
			return "", fmt.Errorf("%w: Razorpay did not confirm the refund", errUnknown)
		}
		return fmt.Sprintf("Refund %s of %s (%s)", out.ID, money(n, strings.ToLower(v.Currency)), orNone(out.Status)), nil
	case "razorpay.subscription.cancel":
		var out razorpaySubscription
		if _, err := r.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(p["subscription"])+"/cancel", map[string]bool{"cancel_at_cycle_end": false}, &out); err != nil {
			return "", err
		}
		if out.Status != "cancelled" {
			return "", fmt.Errorf("%w: Razorpay did not confirm the change", errUnknown)
		}
		return "Subscription cancelled", nil
	}
	return "", errors.New("operation not supported")
}

// PayPal has separate live and sandbox addresses; the account's scope picks one.
type PayPal struct {
	*client
	live bool
}

var paypalKey = regexp.MustCompile(`^([A-Za-z0-9_-]{20,200}):([A-Za-z0-9_-]{20,200})$`)

func newPayPal(c AccountCfg) (*PayPal, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	host := map[string]string{"live": "api-m.paypal.com", "sandbox": "api-m.sandbox.paypal.com"}[c.Scope]
	if host == "" {
		return nil, errors.New("scope must be live or sandbox")
	}
	p := &PayPal{newClient("PayPal", "https://"+host, c.TokenFile, map[string]string{"Accept": "application/json"}), c.Scope == "live"}
	kept := &signIn{}
	p.auth = func(ctx context.Context, key string) (string, error) {
		m := paypalKey.FindStringSubmatch(key)
		if m == nil {
			return "", errors.New("the PayPal key file is damaged")
		}
		return kept.get(key, func() (string, int, error) {
			// A name and password in the address are sent as a Basic header.
			at := url.URL{Scheme: "https", User: url.UserPassword(m[1], m[2]), Host: host, Path: "/v1/oauth2/token"}
			return fetchToken(ctx, p.http, "PayPal", at.String(), url.Values{"grant_type": {"client_credentials"}})
		})
	}
	return p, nil
}

func (p *PayPal) Check(ctx context.Context) error {
	key, err := p.key()
	if err == nil {
		_, err = p.auth(ctx, key)
	}
	return err
}

type paypalMoney struct {
	Currency string `json:"currency_code"`
	Value    string
}

func (p *PayPal) capture(ctx context.Context, a map[string]string) (m paypalMoney, status, created, amount string, err error) {
	var v struct {
		ID, Status string
		Amount     paypalMoney
		Created    string `json:"create_time"`
	}
	if _, err = p.call(ctx, http.MethodGet, "/v2/payments/captures/"+url.PathEscape(a["capture"]), nil, &v); err != nil {
		return
	}
	c := strings.ToLower(v.Amount.Currency)
	paid, bad := units(v.Amount.Value, c)
	if v.ID != a["capture"] || c == "" || bad != nil {
		err = errors.New("PayPal sent an answer that could not be read")
		return
	}
	if v.Status != "COMPLETED" && v.Status != "PARTIALLY_REFUNDED" {
		err = fmt.Errorf("this payment cannot be refunded (%s)", orNone(v.Status))
		return
	}
	n, err := units(a["amount"], c)
	if err == nil && n > paid {
		err = fmt.Errorf("only %s was paid", money(paid, c))
	}
	// PayPal refuses a refund of more than is left after earlier ones.
	return v.Amount, v.Status, v.Created, strings.TrimSuffix(money(n, c), " "+strings.ToUpper(c)), err
}

func (p *PayPal) Inspect(ctx context.Context, op string, a map[string]string) (map[string]string, error) {
	switch op {
	case "paypal.payment.refund":
		m, status, created, amount, err := p.capture(ctx, a)
		if err != nil {
			return nil, err
		}
		part := map[bool]string{true: "yes, see PayPal for how much", false: "no"}
		return map[string]string{"Refund": amount + " " + m.Currency, "Paid": m.Value + " " + m.Currency, "Partly refunded before": part[status == "PARTIALLY_REFUNDED"], "Paid on": orNone(created), "Mode": mode(p.live)}, nil
	case "paypal.subscription.cancel":
		var v struct {
			ID, Status string
			Plan       string `json:"plan_id"`
			Start      string `json:"start_time"`
			Subscriber struct {
				Email string `json:"email_address"`
			}
		}
		if _, err := p.call(ctx, http.MethodGet, "/v1/billing/subscriptions/"+url.PathEscape(a["subscription"]), nil, &v); err != nil {
			return nil, err
		}
		if v.ID != a["subscription"] || v.Status == "" {
			return nil, errors.New("PayPal sent an answer that could not be read")
		}
		if v.Status != "ACTIVE" && v.Status != "SUSPENDED" {
			return nil, fmt.Errorf("this subscription cannot be cancelled (%s)", v.Status)
		}
		return map[string]string{"Status": v.Status, "Plan": orNone(v.Plan), "Customer": orNone(v.Subscriber.Email), "Started": orNone(v.Start), "Mode": mode(p.live)}, nil
	}
	return nil, errors.New("operation not supported")
}

func (p *PayPal) Execute(ctx context.Context, op string, a map[string]string) (string, error) {
	switch op {
	case "paypal.payment.refund":
		m, _, _, amount, err := p.capture(ctx, a)
		if err != nil {
			return "", err
		}
		var out struct{ ID, Status string }
		if _, err := p.call(ctx, http.MethodPost, "/v2/payments/captures/"+url.PathEscape(a["capture"])+"/refund", map[string]any{"amount": map[string]string{"value": amount, "currency_code": m.Currency}}, &out); err != nil {
			return "", err
		}
		if out.Status == "FAILED" || out.Status == "CANCELLED" {
			return "", errors.New("PayPal could not make the refund")
		}
		if out.ID == "" {
			return "", fmt.Errorf("%w: PayPal did not confirm the refund", errUnknown)
		}
		return fmt.Sprintf("Refund %s of %s %s (%s)", out.ID, amount, m.Currency, orNone(strings.ToLower(out.Status))), nil
	case "paypal.subscription.cancel":
		if _, err := p.call(ctx, http.MethodPost, "/v1/billing/subscriptions/"+url.PathEscape(a["subscription"])+"/cancel", map[string]string{"reason": "Approved in Countersign"}, nil); err != nil {
			return "", err
		}
		return "Subscription cancelled", nil
	}
	return "", errors.New("operation not supported")
}
