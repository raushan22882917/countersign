package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Stripe struct{ *client }

func newStripe(base string, c AccountCfg) (*Stripe, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	// The version is fixed so that Stripe's answers keep the shape read here.
	return &Stripe{newClient("Stripe", base, c.TokenFile, map[string]string{"Stripe-Version": "2026-09-30.endive"})}, nil
}

func (s *Stripe) Check(ctx context.Context) error {
	for _, p := range []string{"payment_intents", "charges", "subscriptions", "customers"} {
		if _, err := s.call(ctx, http.MethodGet, "/v1/"+p+"?limit=1", nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// decimals is how many digits of an amount come after the point. Stripe counts
// ISK and UGX in hundredths although they have none.
func decimals(currency string) int {
	switch currency {
	case "bif", "clp", "djf", "gnf", "jpy", "kmf", "krw", "mga", "pyg", "rwf", "vnd", "vuv", "xaf", "xof", "xpf":
		return 0
	case "bhd", "jod", "kwd", "omr", "tnd":
		return 3
	}
	return 2
}

func money(n int64, currency string) string {
	d, s := decimals(currency), strconv.FormatInt(n, 10)
	if d > 0 {
		for len(s) <= d {
			s = "0" + s
		}
		s = s[:len(s)-d] + "." + s[len(s)-d:]
	}
	return s + " " + strings.ToUpper(currency)
}

// units turns "12.5" into 1250 for a currency with two decimals.
func units(amount, currency string) (int64, error) {
	whole, part, _ := strings.Cut(amount, ".")
	d := decimals(currency)
	if len(part) > d {
		return 0, fmt.Errorf("%s has at most %d digits after the point", strings.ToUpper(currency), d)
	}
	n, err := strconv.ParseInt(whole+part+strings.Repeat("0", d-len(part)), 10, 64)
	if err != nil || n < 1 {
		return 0, errors.New("the amount is not valid")
	}
	return n, nil
}

type stripePayment struct {
	ID       string
	Livemode bool
	Status   string
	Currency string
	Received int64 `json:"amount_received"`
	Customer string
	Charge   *struct {
		ID       string
		Refunded int64 `json:"amount_refunded"`
	} `json:"latest_charge"`
}

func (s *Stripe) payment(ctx context.Context, p map[string]string) (v stripePayment, n int64, err error) {
	if _, err = s.call(ctx, http.MethodGet, "/v1/payment_intents/"+url.PathEscape(p["payment"])+"?expand[]=latest_charge", nil, &v); err != nil {
		return
	}
	if v.ID != p["payment"] || v.Currency == "" {
		return v, 0, errors.New("Stripe sent an answer that could not be read")
	}
	if v.Status != "succeeded" || v.Charge == nil {
		return v, 0, errors.New("this payment has not been paid, so there is nothing to refund")
	}
	if n, err = units(p["amount"], v.Currency); err != nil {
		return
	}
	if left := v.Received - v.Charge.Refunded; n > left {
		return v, 0, fmt.Errorf("only %s of this payment is left to refund", money(left, v.Currency))
	}
	return
}

func mode(live bool) string {
	if live {
		return "Live, real money"
	}
	return "Test, no real money"
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func (s *Stripe) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	day := func(n int64) string {
		if n == 0 {
			return "none"
		}
		return time.Unix(n, 0).UTC().Format("2006-01-02")
	}
	switch op {
	case "stripe.payment.refund":
		v, n, err := s.payment(ctx, p)
		if err != nil {
			return nil, err
		}
		return map[string]string{"Refund": money(n, v.Currency), "Paid": money(v.Received, v.Currency), "Already refunded": money(v.Charge.Refunded, v.Currency),
			"Customer": orNone(v.Customer), "Mode": mode(v.Livemode)}, nil
	case "stripe.subscription.cancel_now", "stripe.subscription.cancel_later":
		var v struct {
			ID, Status, Customer string
			Livemode             bool
			Later                bool `json:"cancel_at_period_end"`
			Created              int64
			Items                struct {
				Data []struct {
					Quantity int64
					End      int64 `json:"current_period_end"`
					Price    struct {
						Amount   *int64 `json:"unit_amount"`
						Currency string
					}
				}
			}
		}
		if _, err := s.call(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(p["subscription"]), nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["subscription"] {
			return nil, errors.New("Stripe sent an answer that could not be read")
		}
		if v.Status == "canceled" || v.Status == "incomplete_expired" {
			return nil, errors.New("this subscription has already ended")
		}
		if v.Later && op == "stripe.subscription.cancel_later" {
			return nil, errors.New("this subscription is already set to end after this period")
		}
		items, end := []string{}, int64(0)
		for _, i := range v.Items.Data {
			price := "a variable price"
			if i.Price.Amount != nil {
				price = money(*i.Price.Amount, i.Price.Currency)
			}
			items, end = append(items, fmt.Sprintf("%d × %s", i.Quantity, price)), max(end, i.End)
		}
		return map[string]string{"Customer": orNone(v.Customer), "Status": v.Status, "Price": orNone(strings.Join(items, ", ")), "Paid period ends": day(end), "Started": day(v.Created), "Mode": mode(v.Livemode)}, nil
	case "stripe.customer.delete":
		var v struct {
			ID, Name, Email   string
			Deleted, Livemode bool
			Created           int64
		}
		if _, err := s.call(ctx, http.MethodGet, "/v1/customers/"+url.PathEscape(p["customer"]), nil, &v); err != nil {
			return nil, err
		}
		if v.ID != p["customer"] {
			return nil, errors.New("Stripe sent an answer that could not be read")
		}
		if v.Deleted {
			return nil, errors.New("this customer was already deleted")
		}
		var subs struct {
			Data []struct{ ID string }
			More bool `json:"has_more"`
		}
		if _, err := s.call(ctx, http.MethodGet, "/v1/subscriptions?limit=100&customer="+url.QueryEscape(v.ID), nil, &subs); err != nil {
			return nil, err
		}
		n := strconv.Itoa(len(subs.Data))
		if subs.More {
			n = "more than " + n
		}
		return map[string]string{"Name": orNone(v.Name), "Email": orNone(v.Email), "Subscriptions that end": n, "Created": day(v.Created), "Mode": mode(v.Livemode)}, nil
	}
	return nil, errors.New("operation not supported")
}

func (s *Stripe) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	var v struct {
		Status  string
		Deleted bool
		Later   bool `json:"cancel_at_period_end"`
	}
	unsure := fmt.Errorf("%w: Stripe did not confirm the change", errUnknown)
	switch op {
	case "stripe.payment.refund":
		pay, n, err := s.payment(ctx, p)
		if err != nil {
			return "", err
		}
		if _, err := s.call(ctx, http.MethodPost, "/v1/refunds", url.Values{"payment_intent": {pay.ID}, "amount": {strconv.FormatInt(n, 10)}}, &v); err != nil {
			return "", err
		}
		switch v.Status {
		case "succeeded":
			return "Refunded " + money(n, pay.Currency), nil
		case "pending", "requires_action":
			return "Stripe accepted the refund of " + money(n, pay.Currency) + ". It is not finished yet", nil
		case "failed", "canceled":
			return "", errors.New("Stripe reported that the refund " + map[string]string{"failed": "failed", "canceled": "was cancelled"}[v.Status])
		}
		return "", unsure
	case "stripe.subscription.cancel_later":
		if _, err := s.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(p["subscription"]), url.Values{"cancel_at_period_end": {"true"}}, &v); err != nil {
			return "", err
		}
		if !v.Later {
			return "", unsure
		}
		return "The subscription ends after this period", nil
	case "stripe.subscription.cancel_now":
		if _, err := s.call(ctx, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(p["subscription"]), nil, &v); err != nil {
			return "", err
		}
		if v.Status != "canceled" {
			return "", unsure
		}
		return "Subscription ended", nil
	case "stripe.customer.delete":
		if _, err := s.call(ctx, http.MethodDelete, "/v1/customers/"+url.PathEscape(p["customer"]), nil, &v); err != nil {
			return "", err
		}
		if !v.Deleted {
			return "", unsure
		}
		return "Customer deleted", nil
	}
	return "", errors.New("operation not supported")
}
