package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
)

const stripeVersion = "2026-04-22.dahlia"

type StripeSettings struct {
	SecretKey     string
	WebhookSecret string
	API           string
	Product       string
	Monthly       string
	Yearly        string
}

type Stripe struct {
	settings StripeSettings
	client   *http.Client
}

func NewStripe(settings StripeSettings) *Stripe {
	settings.API = strings.TrimRight(settings.API, "/")
	return &Stripe{
		settings: settings,
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type Checkout struct {
	Workspace  string
	Mail       string
	Customer   string
	Interval   string
	Coupon     string
	SuccessURL string
	CancelURL  string
}

func (s *Stripe) Price(interval string) string {
	switch interval {
	case "monthly":
		return s.settings.Monthly
	case "yearly":
		return s.settings.Yearly
	}
	return ""
}

func (s *Stripe) Checkout(ctx context.Context, c Checkout) (string, error) {
	price := s.Price(c.Interval)
	if price == "" {
		return "", fmt.Errorf("pay monthly or yearly, not %q", c.Interval)
	}
	form := url.Values{
		"mode":                      {"subscription"},
		"line_items[0][price]":      {price},
		"line_items[0][quantity]":   {"1"},
		"success_url":               {c.SuccessURL},
		"cancel_url":                {c.CancelURL},
		"client_reference_id":       {c.Workspace},
		"metadata[workspace_id]":    {c.Workspace},
		"managed_payments[enabled]": {"true"},
		"subscription_data[metadata][workspace_id]": {c.Workspace},
	}
	if c.Customer != "" {
		form.Set("customer", c.Customer)
	} else {
		form.Set("customer_email", c.Mail)
	}
	if c.Coupon != "" {
		form.Set("discounts[0][coupon]", c.Coupon)
	} else {
		form.Set("allow_promotion_codes", "true")
	}
	var session struct {
		URL string `json:"url"`
	}
	if err := s.call(ctx, http.MethodPost, "/v1/checkout/sessions", form, &session); err != nil {
		return "", err
	}
	if session.URL == "" {
		return "", errors.New("stripe: the checkout has no address")
	}
	return session.URL, nil
}

func (s *Stripe) Portal(ctx context.Context, customer, back string) (string, error) {
	var session struct {
		URL string `json:"url"`
	}
	form := url.Values{"customer": {customer}, "return_url": {back}}
	if err := s.call(ctx, http.MethodPost, "/v1/billing_portal/sessions", form, &session); err != nil {
		return "", err
	}
	return session.URL, nil
}

type Subscription struct {
	ID       string            `json:"id"`
	Customer string            `json:"customer"`
	Status   string            `json:"status"`
	Metadata map[string]string `json:"metadata"`
	Items    struct {
		Data []SubscriptionItem `json:"data"`
	} `json:"items"`
}

type SubscriptionItem struct {
	CurrentPeriodEnd int64 `json:"current_period_end"`
	Price            struct {
		ID      string `json:"id"`
		Product string `json:"product"`
	} `json:"price"`
}

func (sub Subscription) PaidUntil() time.Time {
	var end int64
	for _, item := range sub.Items.Data {
		end = max(end, item.CurrentPeriodEnd)
	}
	if end == 0 {
		return time.Time{}
	}
	return time.Unix(end, 0).UTC()
}

func (sub Subscription) Active() bool {
	switch sub.Status {
	case "active", "trialing", "past_due":
		return true
	}
	return false
}

func (s *Stripe) Sells(sub Subscription) bool {
	for _, item := range sub.Items.Data {
		price := item.Price
		if (price.Product != "" && price.Product == s.settings.Product) ||
			(price.ID != "" && (price.ID == s.settings.Monthly || price.ID == s.settings.Yearly)) {
			return true
		}
	}
	return false
}

func (s *Stripe) Subscription(ctx context.Context, id string) (Subscription, error) {
	var sub Subscription
	err := s.call(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(id), nil, &sub)
	return sub, err
}

func (s *Stripe) ActiveSubscription(ctx context.Context, workspaceID, excludeID string) (Subscription, bool, error) {
	if workspaceID == "" {
		return Subscription{}, false, nil
	}
	var list struct {
		Data []Subscription `json:"data"`
	}
	query := url.Values{
		"query": {`metadata["workspace_id"]:` + strconv.Quote(workspaceID)},
		"limit": {"100"},
	}
	if err := s.call(ctx, http.MethodGet, "/v1/subscriptions/search?"+query.Encode(), nil, &list); err != nil {
		return Subscription{}, false, err
	}
	var best Subscription
	found := false
	for _, candidate := range list.Data {
		if candidate.ID == excludeID || candidate.ID == "" {
			continue
		}
		sub, err := s.Subscription(ctx, candidate.ID)
		if err != nil {
			return Subscription{}, false, err
		}
		if !sub.Active() || !s.Sells(sub) || sub.Metadata["workspace_id"] != workspaceID {
			continue
		}
		if !found || sub.PaidUntil().After(best.PaidUntil()) {
			best = sub
			found = true
		}
	}
	return best, found, nil
}

func (s *Stripe) call(ctx context.Context, method, path string, form url.Values, out any) error {
	var reqBody io.Reader
	if form != nil {
		reqBody = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, s.settings.API+path, reqBody)
	if err != nil {
		return err
	}
	request.SetBasicAuth(s.settings.SecretKey, "")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Header.Set("Stripe-Version", stripeVersion)
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	if response.StatusCode/100 != 2 {
		var answer struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &answer)
		return fmt.Errorf("stripe: %s %s: HTTP %d: %s", method, path, response.StatusCode, answer.Error.Message)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("stripe: %s %s: %w", method, path, err)
	}
	return nil
}

type StripeEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

var ErrSignature = errors.New("stripe: the webhook's signature is wrong or too old")

const signatureTolerance = 5 * time.Minute

func (s *Stripe) Event(payload []byte, signature string, now time.Time) (StripeEvent, error) {
	var event StripeEvent
	var stamp string
	var signatures []string
	for _, part := range strings.Split(signature, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch key {
		case "t":
			stamp = value
		case "v1":
			signatures = append(signatures, value)
		}
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || s.settings.WebhookSecret == "" {
		return event, ErrSignature
	}
	if age := now.Sub(time.Unix(seconds, 0)); age > signatureTolerance || age < -signatureTolerance {
		return event, ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(s.settings.WebhookSecret))
	mac.Write([]byte(stamp + "."))
	mac.Write(payload)
	want := mac.Sum(nil)
	for _, text := range signatures {
		got, err := hex.DecodeString(text)
		if err == nil && hmac.Equal(got, want) {
			return event, json.Unmarshal(payload, &event)
		}
	}
	return event, ErrSignature
}

type Billing struct {
	Status       string
	Customer     string
	Subscription string
	PaidUntil    time.Time
}

func (s *Store) ByStripeCustomer(customer string) (model.Workspace, error) {
	if customer == "" {
		return model.Workspace{}, ErrNotFound
	}
	return s.one(`SELECT `+columns+` FROM `+from+` WHERE subscriptions.stripe_customer = ? ORDER BY workspaces.created LIMIT 1`, customer)
}

func (s *Store) SetBilling(id string, b Billing) (bool, error) {
	var paidUntil any
	if !b.PaidUntil.IsZero() {
		paidUntil = b.PaidUntil.Unix()
	}
	if b.Status == "ended" {
		return s.endBilling(id, b, paidUntil)
	}
	result, err := s.db.Exec(`UPDATE subscriptions SET status = ?, stripe_customer = ?, stripe_subscription = ?, paid_until = ?,
		ended = NULL WHERE workspace_id = ? AND status != ?`,
		b.Status, b.Customer, b.Subscription, paidUntil, id, b.Status)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if changed > 0 {
		return true, nil
	}
	_, err = s.db.Exec(`UPDATE subscriptions SET stripe_customer = ?, stripe_subscription = ?, paid_until = ? WHERE workspace_id = ?`,
		b.Customer, b.Subscription, paidUntil, id)
	return false, err
}

func (s *Store) endBilling(id string, b Billing, paidUntil any) (bool, error) {
	result, err := s.db.Exec(`UPDATE subscriptions SET status = 'ended', stripe_customer = ?, stripe_subscription = ?, paid_until = ?,
		ended = coalesce(ended, ?) WHERE workspace_id = ? AND status != 'ended' AND stripe_subscription = ?`,
		b.Customer, b.Subscription, paidUntil, time.Now().Unix(), id, b.Subscription)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if changed > 0 {
		return true, nil
	}
	_, err = s.db.Exec(`UPDATE subscriptions SET stripe_customer = ?, stripe_subscription = ?, paid_until = ? WHERE workspace_id = ? AND stripe_subscription = ?`,
		b.Customer, b.Subscription, paidUntil, id, b.Subscription)
	return false, err
}
