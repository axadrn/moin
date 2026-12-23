package routes

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/service"
)

const webhookSecret = "whsec_test"

type fakeStripe struct {
	mu        sync.Mutex
	subs      map[string]map[string]any
	checkout  url.Values
	cancelled []string
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ParseForm()
	id := strings.TrimPrefix(r.URL.Path, "/v1/subscriptions/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/checkout/sessions":
		f.checkout = r.PostForm
		w.Write([]byte(`{"url":"https://checkout.stripe.test/c/1"}`))
	case r.Method == "POST" && r.URL.Path == "/v1/billing_portal/sessions":
		w.Write([]byte(`{"url":"https://billing.stripe.test/p/` + r.PostForm.Get("customer") + `"}`))
	case r.Method == "GET" && f.subs[id] != nil:
		json.NewEncoder(w).Encode(f.subs[id])
	case r.Method == "DELETE" && f.subs[id] != nil:
		f.cancelled = append(f.cancelled, id)
		f.subs[id]["status"] = "canceled"
		json.NewEncoder(w).Encode(f.subs[id])
	default:
		http.Error(w, `{"error":{"message":"No such thing"}}`, http.StatusNotFound)
	}
}

func (f *fakeStripe) subscription(id, customer, status, price, product, workspaceID string, end time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[id] = map[string]any{
		"id": id, "customer": customer, "status": status,
		"metadata": map[string]string{"workspace_id": workspaceID},
		"items": map[string]any{"data": []any{map[string]any{
			"current_period_end": end.Unix(),
			"price":              map[string]string{"id": price, "product": product},
		}}},
	}
}

func billingSite(t *testing.T) (*httptest.Server, *http.Client, *outbox, *fakeStripe, *service.Store, *sql.DB) {
	t.Helper()
	fake := &fakeStripe{subs: map[string]map[string]any{}}
	stripeServer := httptest.NewServer(fake)
	t.Cleanup(stripeServer.Close)

	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	mails := &outbox{}
	server := httptest.NewUnstartedServer(nil)
	appURL := "http://" + server.Listener.Addr().String()
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails, appURL), mails, service.NewGitHub("", "", "", ""), appURL, false)
	cloud.Stripe = service.NewStripe(service.StripeSettings{
		SecretKey: "sk_test", WebhookSecret: webhookSecret, API: stripeServer.URL,
		Product: "prod_cloud", Monthly: "price_monthly", Yearly: "price_yearly",
	})
	site, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = site
	server.Start()
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if !strings.HasPrefix(r.URL.String(), appURL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	return server, browser, mails, fake, store, database
}

func sendEvent(t *testing.T, server *httptest.Server, secret, kind string, object map[string]any) int {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"id": "evt_" + kind, "type": kind, "data": map[string]any{"object": object}})
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "." + string(payload)))
	request, _ := http.NewRequest("POST", server.URL+"/webhooks/payment", bytes.NewReader(payload))
	request.Header.Set("Stripe-Signature", "t="+stamp+",v1="+hex.EncodeToString(mac.Sum(nil)))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

func TestSubscribe(t *testing.T) {
	server, browser, mails, fake, store, _ := billingSite(t)
	signIn(t, server, browser, mails, "ada@example.com")
	space, _ := store.SignIn("ada@example.com")
	if page := body(t, browser, server.URL+"/cloud/plan"); !strings.Contains(page, "$49 a year") || strings.Contains(page, `href="/cloud/billing"`) {
		t.Fatalf("a trial shows the offer, without billing: %s", page)
	}

	response, err := browser.PostForm(server.URL+"/cloud/subscribe", url.Values{"interval": {"yearly"}})
	if err != nil || response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "https://checkout.stripe.test/c/1" {
		t.Fatalf("subscribe: %v %v to %q", err, response.Status, response.Header.Get("Location"))
	}
	if fake.checkout.Get("line_items[0][price]") != "price_yearly" || fake.checkout.Get("client_reference_id") != space.ID || fake.checkout.Get("customer_email") != "ada@example.com" {
		t.Errorf("checkout: %v", fake.checkout)
	}

	end := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC()
	fake.subscription("sub_1", "cus_1", "active", "price_yearly", "prod_cloud", space.ID, end)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_1", "customer": "cus_1", "subscription": "sub_1", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("checkout event: %d", status)
	}
	space, _ = store.Workspace(space.ID)
	if space.Status != "paid" || space.StripeCustomer != "cus_1" || space.StripeSubscription != "sub_1" || !space.PaidUntil.Equal(end) {
		t.Fatalf("after the checkout: %+v", space)
	}
	page := body(t, browser, server.URL+"/cloud/plan")
	if strings.Contains(page, "$49 a year") || !strings.Contains(page, `href="/cloud/billing"`) || !strings.Contains(page, "Paid until") {
		t.Errorf("a paid workspace shows billing, no offer: %s", page)
	}
	response, _ = browser.Get(server.URL + "/cloud/billing")
	if response.Header.Get("Location") != "https://billing.stripe.test/p/cus_1" {
		t.Errorf("billing went to %q", response.Header.Get("Location"))
	}

	sent := len(mails.sent)
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.updated", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
		t.Fatalf("updated event: %d", status)
	}
	if space, _ = store.Workspace(space.ID); space.Status != "paid" || len(mails.sent) != sent {
		t.Errorf("after the update: %+v, %d mails", space, len(mails.sent)-sent)
	}

	fake.subscription("sub_1", "cus_1", "canceled", "price_yearly", "prod_cloud", space.ID, end)
	for range 2 {
		if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
			t.Fatalf("deleted event: %d", status)
		}
	}
	if space, _ = store.Workspace(space.ID); space.Status != "ended" {
		t.Errorf("after the end: %+v", space)
	}
	if len(mails.sent) != sent+1 || !strings.Contains(mails.last(t).Subject, "ended") {
		t.Errorf("one mail about the end, got %d: %+v", len(mails.sent)-sent, mails.last(t))
	}
	if page := body(t, browser, server.URL+"/cloud"); !strings.Contains(page, "Alerts are off") || strings.Contains(page, "trial") {
		t.Errorf("an ended subscription is no trial: %s", page)
	}
}

func TestWebhookSignature(t *testing.T) {
	server, _, _, fake, store, _ := billingSite(t)
	space, _ := store.SignIn("ada@example.com")
	fake.subscription("sub_1", "cus_1", "active", "price_yearly", "prod_cloud", space.ID, time.Now().Add(time.Hour))
	if status := sendEvent(t, server, "whsec_other", "customer.subscription.updated", map[string]any{"id": "sub_1"}); status != http.StatusBadRequest {
		t.Errorf("a wrong signature: %d", status)
	}
	if space, _ = store.Workspace(space.ID); space.Status != "trial" {
		t.Errorf("a wrong signature changed the plan: %+v", space)
	}
}

func TestDeleteAccountCancels(t *testing.T) {
	server, browser, mails, fake, store, _ := billingSite(t)
	signIn(t, server, browser, mails, "ada@example.com")
	space, _ := store.SignIn("ada@example.com")
	fake.subscription("sub_1", "cus_1", "active", "price_monthly", "prod_cloud", space.ID, time.Now().Add(time.Hour))
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.updated", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
		t.Fatalf("event: %d", status)
	}
	response, err := browser.PostForm(server.URL+"/cloud/delete", url.Values{"mail": {"ada@example.com"}})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("delete: %v %v", err, response.Status)
	}
	if len(fake.cancelled) != 1 || fake.cancelled[0] != "sub_1" {
		t.Errorf("cancelled %v", fake.cancelled)
	}
	if _, err := store.Workspace(space.ID); err == nil {
		t.Error("the workspace is still there")
	}
	if !strings.Contains(mails.last(t).Subject, "cancelled") {
		t.Errorf("last mail: %+v", mails.last(t))
	}
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
		t.Errorf("the end of a deleted account's subscription: %d", status)
	}
}

func TestCLIBilling(t *testing.T) {
	server, _, _, fake, store, _ := billingSite(t)
	cli := http.DefaultClient

	postJSON(t, cli, server.URL+"/api/cloud/billing", "", nil, http.StatusUnauthorized, nil)
	postJSON(t, cli, server.URL+"/api/cloud/billing", "wrong-token", nil, http.StatusUnauthorized, nil)

	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}

	var answer struct {
		URL string `json:"url"`
	}
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusOK, &answer)
	if answer.URL != "https://checkout.stripe.test/c/1" {
		t.Fatalf("trial billing URL = %q, want checkout URL", answer.URL)
	}
	if fake.checkout.Get("line_items[0][price]") != "price_yearly" || fake.checkout.Get("client_reference_id") != space.ID || fake.checkout.Get("customer_email") != "ada@example.com" {
		t.Errorf("trial checkout form = %v", fake.checkout)
	}

	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, map[string]string{"interval": "monthly"}, http.StatusOK, &answer)
	if answer.URL != "https://checkout.stripe.test/c/1" || fake.checkout.Get("line_items[0][price]") != "price_monthly" {
		t.Errorf("monthly checkout = %q, price = %q", answer.URL, fake.checkout.Get("line_items[0][price]"))
	}

	postJSON(t, cli, server.URL+"/api/cloud/billing", token, map[string]string{"interval": "weekly"}, http.StatusBadRequest, nil)

	if err := store.SetBilling(space.ID, service.Billing{Status: "paid", Customer: "cus_1", Subscription: "sub_1", PaidUntil: time.Now().Add(30 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusOK, &answer)
	if answer.URL != "https://billing.stripe.test/p/cus_1" {
		t.Fatalf("paid billing URL = %q, want portal URL", answer.URL)
	}

	if err := store.SetBilling(space.ID, service.Billing{Status: "ended", Customer: "cus_1", Subscription: "sub_1"}); err != nil {
		t.Fatal(err)
	}
	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusOK, &answer)
	if answer.URL != "https://checkout.stripe.test/c/1" || fake.checkout.Get("customer") != "cus_1" {
		t.Errorf("ended checkout = %q, customer = %q", answer.URL, fake.checkout.Get("customer"))
	}

	if err := store.SetBilling(space.ID, service.Billing{Status: "paid", Customer: "", Subscription: ""}); err != nil {
		t.Fatal(err)
	}
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusConflict, nil)

	noStripe, _, mails := testSite(t)
	var login struct{ Secret, Code, URL string }
	postJSON(t, cli, noStripe.URL+"/api/cli/login", "", nil, http.StatusOK, &login)
	noStripeJar, _ := cookiejar.New(nil)
	noStripeBrowser := &http.Client{Jar: noStripeJar}
	signIn(t, noStripe, noStripeBrowser, mails, "ada@example.com")
	response, err := noStripeBrowser.PostForm(noStripe.URL+"/cli", url.Values{"code": {login.Code}})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("allow cli: %v %v", err, response.Status)
	}
	response.Body.Close()
	var session struct{ Token string }
	postJSON(t, cli, noStripe.URL+"/api/cli/login/finish", "", map[string]string{"secret": login.Secret}, http.StatusOK, &session)
	postJSON(t, cli, noStripe.URL+"/api/cloud/billing", session.Token, nil, http.StatusServiceUnavailable, nil)
}
