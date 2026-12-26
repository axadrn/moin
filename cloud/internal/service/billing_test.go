package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func sign(secret string, payload []byte, at time.Time) string {
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "." + string(payload)))
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func TestEventSignature(t *testing.T) {
	s := NewStripe(StripeSettings{WebhookSecret: "whsec_test"})
	payload := []byte(`{"id":"evt_1","type":"customer.subscription.updated","data":{"object":{"id":"sub_1"}}}`)
	now := time.Now()

	event, err := s.Event(payload, sign("whsec_test", payload, now), now)
	if err != nil || event.Type != "customer.subscription.updated" || string(event.Data.Object) != `{"id":"sub_1"}` {
		t.Fatalf("signed event: %+v, %v", event, err)
	}
	both := sign("whsec_old", payload, now) + ",v1=" + sign("whsec_test", payload, now)[len("t=1700000000,v1="):]
	if _, err := s.Event(payload, both, now); err != nil {
		t.Errorf("two signatures, one right: %v", err)
	}
	for name, header := range map[string]string{
		"another secret": sign("whsec_other", payload, now),
		"too old":        sign("whsec_test", payload, now.Add(-10*time.Minute)),
		"no header":      "",
		"no v1":          "t=" + strconv.FormatInt(now.Unix(), 10),
	} {
		if _, err := s.Event(payload, header, now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v, want ErrSignature", name, err)
		}
	}
	changed := []byte(`{"id":"evt_1","type":"customer.subscription.deleted"}`)
	if _, err := s.Event(changed, sign("whsec_test", payload, now), now); !errors.Is(err, ErrSignature) {
		t.Errorf("a changed payload: %v", err)
	}
}

func TestSells(t *testing.T) {
	s := NewStripe(StripeSettings{Product: "prod_cloud", Monthly: "price_m", Yearly: "price_y"})
	with := func(price, product string) Subscription {
		var item SubscriptionItem
		item.Price.ID, item.Price.Product = price, product
		var sub Subscription
		sub.Items.Data = []SubscriptionItem{item}
		return sub
	}
	for _, c := range []struct {
		price, product string
		want           bool
	}{
		{"price_y", "prod_cloud", true},
		{"price_2025_monthly", "prod_cloud", true},
		{"price_m", "", true},
		{"price_other", "prod_other", false},
		{"", "", false},
	} {
		if got := s.Sells(with(c.price, c.product)); got != c.want {
			t.Errorf("%s of %s: %v, want %v", c.price, c.product, got, c.want)
		}
	}
}

func TestSetBillingStaleEndedDoesNotCancelNewerSubscription(t *testing.T) {
	store := testStore(t)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	firstEnd := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second).UTC()
	secondEnd := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC()

	if changed, err := store.SetBilling(space.ID, Billing{
		Status: "paid", Customer: "cus_1", Subscription: "sub_old", PaidUntil: firstEnd,
	}); err != nil || !changed {
		t.Fatalf("first paid: changed=%v err=%v", changed, err)
	}
	if _, err := store.SetBilling(space.ID, Billing{
		Status: "paid", Customer: "cus_1", Subscription: "sub_new", PaidUntil: secondEnd,
	}); err != nil {
		t.Fatalf("second paid: %v", err)
	}

	changed, err := store.SetBilling(space.ID, Billing{
		Status: "ended", Customer: "cus_1", Subscription: "sub_old", PaidUntil: firstEnd,
	})
	if err != nil || changed {
		t.Fatalf("stale ended: changed=%v err=%v, want false, nil", changed, err)
	}
	got, err := store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "paid" || got.StripeSubscription != "sub_new" || !got.PaidUntil.Equal(secondEnd) {
		t.Fatalf("stale ended overwrote active subscription: %+v", got)
	}
}

func TestStripeRefusesRedirects(t *testing.T) {
	redirectHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectHit = true
		_, _ = w.Write([]byte(`{"id":"sub_1","status":"active"}`))
	}))
	defer target.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer api.Close()

	stripe := NewStripe(StripeSettings{SecretKey: "sk_test_secret", API: api.URL})
	if _, err := stripe.Subscription(t.Context(), "sub_1"); err == nil {
		t.Fatal("Subscription succeeded on redirect, want error")
	}
	if redirectHit {
		t.Error("Stripe client followed redirect and leaked credentials")
	}
}
