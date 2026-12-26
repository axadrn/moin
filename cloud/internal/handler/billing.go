package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/build"
)

func (c *Cloud) CLIBilling(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	if c.Stripe == nil {
		http.Error(w, "Billing is not set up on this "+build.Name+" cloud.", http.StatusServiceUnavailable)
		return
	}
	if space.Status == "paid" {
		c.cliBillingPortal(w, r, space)
		return
	}
	c.cliBillingCheckout(w, r, space)
}

func (c *Cloud) cliBillingPortal(w http.ResponseWriter, r *http.Request, space model.Workspace) {
	if space.StripeCustomer == "" {
		http.Error(w, "No billing account is linked to this workspace.", http.StatusConflict)
		return
	}
	address, err := c.Stripe.Portal(r.Context(), space.StripeCustomer, c.appURL+"/done")
	if err != nil {
		slog.Error("portal not opened", "workspace", space.ID, "error", err)
		http.Error(w, "Billing did not open. Try again in a minute.", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": address})
}

func (c *Cloud) cliBillingCheckout(w http.ResponseWriter, r *http.Request, space model.Workspace) {
	var body struct {
		Interval string `json:"interval"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			http.Error(w, "could not read billing request", http.StatusBadRequest)
			return
		}
	}
	if body.Interval == "" {
		body.Interval = "yearly"
	}
	if c.Stripe.Price(body.Interval) == "" {
		http.Error(w, "Pay monthly or yearly.", http.StatusBadRequest)
		return
	}
	address, err := c.Stripe.Checkout(r.Context(), service.Checkout{
		Workspace: space.ID, Mail: space.Mail, Customer: space.StripeCustomer,
		Interval: body.Interval, Coupon: space.Coupon,
		SuccessURL: c.appURL + "/done", CancelURL: c.appURL + "/done",
	})
	if err != nil {
		slog.Error("checkout not started", "workspace", space.ID, "error", err)
		http.Error(w, "Checkout did not start. Try again in a minute.", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": address})
}

func (c *Cloud) StripeWebhook(w http.ResponseWriter, r *http.Request) {
	if c.Stripe == nil {
		http.NotFound(w, r)
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	event, err := c.Stripe.Event(payload, r.Header.Get("Stripe-Signature"), time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var object struct {
		ID                string `json:"id"`
		Subscription      string `json:"subscription"`
		ClientReferenceID string `json:"client_reference_id"`
	}
	if err := json.Unmarshal(event.Data.Object, &object); err != nil {
		http.Error(w, "not an event", http.StatusBadRequest)
		return
	}
	var subscription, workspaceID string
	switch event.Type {
	case "checkout.session.completed":
		subscription, workspaceID = object.Subscription, object.ClientReferenceID
	case "customer.subscription.updated", "customer.subscription.deleted":
		subscription = object.ID
	}
	if subscription == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.billingMu.Lock()
	sub, err := c.Stripe.Subscription(r.Context(), subscription)
	var endedMail *service.Mail
	if err == nil {
		endedMail, err = c.applySubscription(r.Context(), sub, workspaceID)
	}
	c.billingMu.Unlock()
	if err != nil {
		slog.Error("stripe event not applied, Stripe sends it again", "event", event.ID, "type", event.Type, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	}
	if endedMail != nil {
		if err := c.mailer.Send(r.Context(), *endedMail); err != nil {
			slog.Error("mail not sent", "subject", endedMail.Subject, "error", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Cloud) applySubscription(ctx context.Context, sub service.Subscription, workspaceID string) (*service.Mail, error) {
	space, err := c.store.ByStripeCustomer(sub.Customer)
	if notFound(err) {
		if workspaceID == "" {
			workspaceID = sub.Metadata["workspace_id"]
		}
		space, err = c.store.Workspace(workspaceID)
	}
	if notFound(err) {
		slog.Warn("stripe subscription of no workspace", "subscription", sub.ID, "customer", sub.Customer)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !c.Stripe.Sells(sub) {
		slog.Error("stripe subscription of another product, plan unchanged", "workspace", space.ID, "subscription", sub.ID)
		return nil, nil
	}
	status := "paid"
	switch {
	case sub.Active():
	case sub.Status == "incomplete":
		return nil, nil
	default:
		if space.StripeSubscription != sub.ID || space.Status != "paid" {
			return nil, nil
		}
		other, found, err := c.Stripe.ActiveSubscription(ctx, space.ID, sub.ID)
		if err != nil {
			return nil, err
		}
		if found {
			sub = other
		} else {
			status = "ended"
		}
	}
	changed, err := c.store.SetBilling(space.ID, service.Billing{Status: status, Customer: sub.Customer, Subscription: sub.ID, PaidUntil: sub.PaidUntil()})
	if err != nil {
		return nil, err
	}
	if status == "ended" && !changed {
		return nil, nil
	}
	slog.Info("plan changed", "workspace", space.ID, "status", status, "subscription", sub.ID)
	if !changed || space.Status != "paid" || status != "ended" {
		return nil, nil
	}
	subject := "Your " + build.Name + " cloud subscription ended"
	text := "Your " + build.Name + " cloud subscription ended. Your servers still report, but alerts and new backups are off.\n\n" +
		"Subscribe again: " + build.Name + " cloud billing"
	return &service.Mail{To: space.Mail, Subject: subject, Text: text}, nil
}
