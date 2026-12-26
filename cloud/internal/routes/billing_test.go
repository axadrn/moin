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
	mu       sync.Mutex
	subs     map[string]map[string]any
	checkout url.Values
	portal   url.Values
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
		f.portal = r.PostForm
		w.Write([]byte(`{"url":"https://billing.stripe.test/p/` + r.PostForm.Get("customer") + `"}`))
	case r.Method == "GET" && r.URL.Path == "/v1/subscriptions/search":
		q := r.URL.Query().Get("query")
		var list []map[string]any
		for _, sub := range f.subs {
			meta, _ := sub["metadata"].(map[string]string)
			if q == `metadata["workspace_id"]:`+strconv.Quote(meta["workspace_id"]) {
				list = append(list, sub)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": list})
	case r.Method == "GET" && f.subs[id] != nil:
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
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails), mails, service.NewGitHub("", "", "", ""), appURL, false)
	cloud.Stripe = service.NewStripe(service.StripeSettings{
		SecretKey: "sk_test", WebhookSecret: webhookSecret, API: stripeServer.URL,
		Product: "prod_cloud", Monthly: "price_monthly", Yearly: "price_yearly",
	})
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)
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
	server, _, mails, fake, store, _ := billingSite(t)
	space, _ := store.SignIn("ada@example.com")

	end := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC()
	fake.subscription("sub_1", "cus_1", "active", "price_yearly", "prod_cloud", space.ID, end)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_1", "customer": "cus_1", "subscription": "sub_1", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("checkout event: %d", status)
	}
	space, _ = store.Workspace(space.ID)
	if space.Status != "paid" || space.StripeCustomer != "cus_1" || space.StripeSubscription != "sub_1" || !space.PaidUntil.Equal(end) {
		t.Fatalf("after the checkout: %+v", space)
	}

	sent := len(mails.sent)
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.updated", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
		t.Fatalf("updated event: %d", status)
	}
	if space, _ = store.Workspace(space.ID); space.Status != "paid" || len(mails.sent) != sent {
		t.Errorf("after the update: %+v, %d mails", space, len(mails.sent)-sent)
	}

	fake.subscription("sub_1", "cus_1", "canceled", "price_yearly", "prod_cloud", space.ID, end)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_1"}); status != http.StatusNoContent {
				t.Errorf("deleted event: %d", status)
			}
		})
	}
	wg.Wait()
	if space, _ = store.Workspace(space.ID); space.Status != "ended" {
		t.Errorf("after the end: %+v", space)
	}
	if len(mails.sent) != sent+1 || !strings.Contains(mails.last(t).Subject, "ended") {
		t.Errorf("one mail about the end, got %d: %+v", len(mails.sent)-sent, mails.last(t))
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

func TestStaleSubscriptionDeletedDoesNotEndNewerSubscription(t *testing.T) {
	server, _, mails, fake, store, _ := billingSite(t)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	firstEnd := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second).UTC()
	secondEnd := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC()
	fake.subscription("sub_old", "cus_1", "active", "price_monthly", "prod_cloud", space.ID, firstEnd)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_1", "customer": "cus_1", "subscription": "sub_old", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("first checkout: %d", status)
	}
	fake.subscription("sub_new", "cus_1", "active", "price_yearly", "prod_cloud", space.ID, secondEnd)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_2", "customer": "cus_1", "subscription": "sub_new", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("second checkout: %d", status)
	}

	sent := len(mails.sent)
	fake.subscription("sub_old", "cus_1", "canceled", "price_monthly", "prod_cloud", space.ID, firstEnd)
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_old"}); status != http.StatusNoContent {
		t.Fatalf("stale deleted event: %d", status)
	}

	space, err = store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if space.Status != "paid" || space.StripeSubscription != "sub_new" || !space.PaidUntil.Equal(secondEnd) {
		t.Fatalf("stale deleted webhook changed active subscription: %+v", space)
	}
	if len(mails.sent) != sent {
		t.Fatalf("stale deleted webhook sent mail: %+v", mails.sent[sent:])
	}
}

func TestDuplicateSubscriptionCancelSwitchesToOtherActiveSubscription(t *testing.T) {
	server, _, mails, fake, store, _ := billingSite(t)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	otherSpace, err := store.SignIn("bob@example.com")
	if err != nil {
		t.Fatal(err)
	}

	firstEnd := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second).UTC()
	secondEnd := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC()
	fake.subscription("sub_old", "cus_1", "active", "price_monthly", "prod_cloud", space.ID, firstEnd)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_1", "customer": "cus_1", "subscription": "sub_old", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("first checkout: %d", status)
	}
	fake.subscription("sub_new", "cus_2", "active", "price_yearly", "prod_cloud", space.ID, secondEnd)
	if status := sendEvent(t, server, webhookSecret, "checkout.session.completed", map[string]any{"id": "cs_2", "customer": "cus_2", "subscription": "sub_new", "client_reference_id": space.ID}); status != http.StatusNoContent {
		t.Fatalf("second checkout: %d", status)
	}
	fake.subscription("sub_other_ws", "cus_1", "active", "price_yearly", "prod_cloud", otherSpace.ID, secondEnd)
	fake.subscription("sub_other_prod", "cus_2", "active", "price_other", "prod_other", space.ID, secondEnd)

	if status := sendEvent(t, server, webhookSecret, "customer.subscription.updated", map[string]any{"id": "sub_old"}); status != http.StatusNoContent {
		t.Fatalf("late active event for sub_old: %d", status)
	}
	space, err = store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if space.StripeSubscription != "sub_old" || space.StripeCustomer != "cus_1" {
		t.Fatalf("expected late active event to point workspace at sub_old on cus_1, got %+v", space)
	}

	sent := len(mails.sent)
	fake.subscription("sub_old", "cus_1", "canceled", "price_monthly", "prod_cloud", space.ID, firstEnd)
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_old"}); status != http.StatusNoContent {
		t.Fatalf("delete sub_old: %d", status)
	}

	space, err = store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if space.Status != "paid" || space.StripeCustomer != "cus_2" || space.StripeSubscription != "sub_new" || !space.PaidUntil.Equal(secondEnd) {
		t.Fatalf("canceling sub_old ended workspace while sub_new on cus_2 was active: %+v", space)
	}
	if len(mails.sent) != sent {
		t.Fatalf("canceling sub_old sent ended mail while sub_new was active: %+v", mails.sent[sent:])
	}

	fake.subscription("sub_new", "cus_2", "canceled", "price_yearly", "prod_cloud", space.ID, secondEnd)
	if status := sendEvent(t, server, webhookSecret, "customer.subscription.deleted", map[string]any{"id": "sub_new"}); status != http.StatusNoContent {
		t.Fatalf("delete sub_new: %d", status)
	}
	space, err = store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if space.Status != "ended" {
		t.Fatalf("after all matching active subscriptions canceled, status = %q, want ended", space.Status)
	}
	if len(mails.sent) != sent+1 {
		t.Fatalf("expected 1 ended mail after last subscription canceled, got %d", len(mails.sent)-sent)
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
	if fake.checkout.Get("line_items[0][price]") != "price_yearly" || fake.checkout.Get("client_reference_id") != space.ID || fake.checkout.Get("customer_email") != "ada@example.com" || fake.checkout.Get("success_url") != server.URL+"/done" || fake.checkout.Get("cancel_url") != server.URL+"/done" {
		t.Errorf("trial checkout form = %v", fake.checkout)
	}

	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, map[string]string{"interval": "monthly"}, http.StatusOK, &answer)
	if answer.URL != "https://checkout.stripe.test/c/1" || fake.checkout.Get("line_items[0][price]") != "price_monthly" {
		t.Errorf("monthly checkout = %q, price = %q", answer.URL, fake.checkout.Get("line_items[0][price]"))
	}

	postJSON(t, cli, server.URL+"/api/cloud/billing", token, map[string]string{"interval": "weekly"}, http.StatusBadRequest, nil)

	if changed, err := store.SetBilling(space.ID, service.Billing{Status: "paid", Customer: "cus_1", Subscription: "sub_1", PaidUntil: time.Now().Add(30 * 24 * time.Hour)}); err != nil || !changed {
		t.Fatalf("SetBilling trial->paid = %v, %v", changed, err)
	}
	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusOK, &answer)
	if answer.URL != "https://billing.stripe.test/p/cus_1" || fake.portal.Get("return_url") != server.URL+"/done" {
		t.Fatalf("paid billing URL = %q, portal = %v, want portal URL with /done return", answer.URL, fake.portal)
	}

	if changed, err := store.SetBilling(space.ID, service.Billing{Status: "ended", Customer: "cus_1", Subscription: "sub_1"}); err != nil || !changed {
		t.Fatalf("SetBilling paid->ended = %v, %v", changed, err)
	}
	if changed, err := store.SetBilling(space.ID, service.Billing{Status: "ended", Customer: "cus_1", Subscription: "sub_1"}); err != nil || changed {
		t.Fatalf("SetBilling ended->ended = %v, %v", changed, err)
	}
	answer.URL = ""
	postJSON(t, cli, server.URL+"/api/cloud/billing", token, nil, http.StatusOK, &answer)
	if answer.URL != "https://checkout.stripe.test/c/1" || fake.checkout.Get("customer") != "cus_1" {
		t.Errorf("ended checkout = %q, customer = %q", answer.URL, fake.checkout.Get("customer"))
	}

	if _, err := store.SetBilling(space.ID, service.Billing{Status: "paid", Customer: "", Subscription: ""}); err != nil {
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
