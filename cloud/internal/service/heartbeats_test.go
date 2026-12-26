package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncOutbox struct {
	mu    sync.Mutex
	mails []Mail
}

func (o *syncOutbox) Send(_ context.Context, mail Mail) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.mails = append(o.mails, mail)
	return nil
}

func (o *syncOutbox) list() []Mail {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.mails)
}

func TestHeartbeatCRUDAndTokenHash(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := store.CreateHeartbeat(space.ID, "Bad Name", 3600, 300); !errors.Is(err, ErrInvalidHeartbeat) {
		t.Errorf("bad name err = %v, want ErrInvalidHeartbeat", err)
	}
	if _, _, err := store.CreateHeartbeat(space.ID, "nightly", 10, 300); !errors.Is(err, ErrInvalidHeartbeat) || !strings.Contains(err.Error(), "pick a time from 1 minute to 31 days") {
		t.Errorf("short interval err = %v, want ErrInvalidHeartbeat with plain range", err)
	}
	if _, _, err := store.CreateHeartbeat(space.ID, "nightly", 3600, -1); !errors.Is(err, ErrInvalidHeartbeat) {
		t.Errorf("negative grace err = %v, want ErrInvalidHeartbeat", err)
	}

	hb, token, err := store.CreateHeartbeat(space.ID, "nightly-backup", 3600, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hb.Name != "nightly-backup" || hb.EverySeconds != 3600 || hb.GraceSeconds != 0 || token == "" {
		t.Fatalf("created = %+v, token=%q", hb, token)
	}

	var storedHash string
	if err := database.QueryRow(`SELECT token_hash FROM heartbeats WHERE id = ?`, hb.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash == token || storedHash != hash(token) {
		t.Errorf("token_hash = %q, want SHA-256 hash", storedHash)
	}

	if _, _, err := store.CreateHeartbeat(space.ID, "nightly-backup", 3600, 300); !errors.Is(err, ErrHeartbeatExists) {
		t.Errorf("duplicate name err = %v, want ErrHeartbeatExists", err)
	}

	list, err := store.ListHeartbeats(space.ID)
	if err != nil || len(list) != 1 || list[0].Name != "nightly-backup" {
		t.Fatalf("list = %+v, err = %v", list, err)
	}

	if err := store.DeleteHeartbeat(space.ID, "nightly-backup"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteHeartbeat(space.ID, "nightly-backup"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing err = %v, want ErrNotFound", err)
	}
}

func TestHeartbeatOverdueAndRecoveryAlerts(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	_, token, err := store.CreateHeartbeat(space.ID, "invoice-cron", 3600, 300)
	if err != nil {
		t.Fatal(err)
	}
	if err := cloud.PingHeartbeat("wrong-token"); !errors.Is(err, ErrUnknownToken) {
		t.Errorf("unknown token err = %v, want ErrUnknownToken", err)
	}

	t0 := time.Now().UTC().Truncate(time.Second)
	if err := cloud.pingHeartbeatAt(token, t0); err != nil {
		t.Fatal(err)
	}
	updatedSpace, err := store.Workspace(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedSpace.TrialEnds.IsZero() {
		t.Fatal("pingHeartbeatAt did not start the workspace trial")
	}

	cloud.checkHeartbeatsAt(t0.Add(3600*time.Second + 299*time.Second))
	cloud.tick(t.Context())
	if len(*mails) != 0 {
		t.Fatalf("within grace period alerted: %+v", *mails)
	}

	overdueAt := t0.Add(3600*time.Second + 300*time.Second)
	cloud.checkHeartbeatsAt(overdueAt)
	cloud.tick(t.Context())
	if len(*mails) != 1 || (*mails)[0].Subject != "invoice-cron missed its ping" {
		t.Fatalf("overdue mails = %+v", *mails)
	}

	cloud.checkHeartbeatsAt(overdueAt.Add(10 * time.Minute))
	cloud.tick(t.Context())
	if len(*mails) != 1 {
		t.Fatalf("already-down heartbeat alerted twice: %+v", *mails)
	}

	if err := cloud.pingHeartbeatAt(token, overdueAt.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	cloud.tick(t.Context())
	if len(*mails) != 2 || (*mails)[1].Subject != "invoice-cron pinged again" || !strings.Contains((*mails)[1].Text, "15m") {
		t.Fatalf("recovery mails = %+v", *mails)
	}
}

func TestHeartbeatNeverPingedAlertsAfterGrace(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	hb, token, err := store.CreateHeartbeat(space.ID, "broken-cron", 3600, 300)
	if err != nil {
		t.Fatal(err)
	}
	t0 := hb.Created
	cloud.started = t0

	cloud.checkHeartbeatsAt(t0.Add(3600*time.Second + 299*time.Second))
	cloud.tick(t.Context())
	if len(*mails) != 0 {
		t.Fatalf("within initial grace alerted: %+v", *mails)
	}

	overdueAt := t0.Add(3600*time.Second + 300*time.Second)
	cloud.checkHeartbeatsAt(overdueAt)
	cloud.tick(t.Context())
	if len(*mails) != 1 || (*mails)[0].Subject != "broken-cron missed its ping" {
		t.Fatalf("never-pinged overdue mails = %+v", *mails)
	}
	if !strings.Contains((*mails)[0].Text, "No ping yet") || strings.Contains((*mails)[0].Text, "0001") {
		t.Fatalf("never-pinged alert text = %q", (*mails)[0].Text)
	}

	if err := cloud.pingHeartbeatAt(token, overdueAt.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	cloud.tick(t.Context())
	if len(*mails) != 2 || (*mails)[1].Subject != "broken-cron pinged again" || !strings.Contains((*mails)[1].Text, "10m") {
		t.Fatalf("recovery mails = %+v", *mails)
	}
}

func TestHeartbeatRestartGracePreventsFalseAlerts(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Now().UTC().Truncate(time.Second)
	hb, _, err := store.CreateHeartbeat(space.ID, "nightly-sync", 3600, 300)
	if err != nil {
		t.Fatal(err)
	}
	oldPing := t0.Add(-10 * time.Hour)
	if _, err := database.Exec(`UPDATE heartbeats SET created = ?, last_ping = ? WHERE id = ?`, oldPing.Unix(), oldPing.Unix(), hb.ID); err != nil {
		t.Fatal(err)
	}

	cloud.started = t0
	cloud.checkHeartbeatsAt(t0.Add(3600*time.Second + 299*time.Second))
	cloud.tick(t.Context())
	if len(*mails) != 0 {
		t.Fatalf("cloud restart triggered false overdue alert: %+v", *mails)
	}

	overdueAt := t0.Add(3600*time.Second + 300*time.Second)
	cloud.checkHeartbeatsAt(overdueAt)
	cloud.tick(t.Context())
	if len(*mails) != 1 || (*mails)[0].Subject != "nightly-sync missed its ping" {
		t.Fatalf("overdue after restart grace = %+v", *mails)
	}
	list, err := store.ListHeartbeats(space.ID)
	if err != nil || len(list) != 1 || !list[0].Down || !list[0].DownSince.Equal(overdueAt) {
		t.Fatalf("heartbeats = %+v, err = %v, want down_since = %v", list, err, overdueAt)
	}
}

func TestHeartbeatRespectsTrialOver(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.StartTrial(space.ID, now.Add(-40*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateHeartbeat(space.ID, "nightly", 60, 60)
	if err != nil {
		t.Fatal(err)
	}
	if err := cloud.pingHeartbeatAt(token, now); err != nil {
		t.Fatal(err)
	}
	cloud.checkHeartbeatsAt(now.Add(5 * time.Minute))
	cloud.tick(t.Context())
	if len(*mails) != 0 {
		t.Errorf("expired trial sent heartbeat alert: %+v", *mails)
	}
	list, err := store.ListHeartbeats(space.ID)
	if err != nil || len(list) != 1 || !list[0].Down {
		t.Fatalf("expected heartbeat to be marked down, got %+v (err=%v)", list, err)
	}
}

func TestHeartbeatOverdueGroupedPerWorkspace(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, name := range []string{"billing-sync", "cleanup-job", "invoice-cron"} {
		_, token, err := store.CreateHeartbeat(space.ID, name, 60, 60)
		if err != nil {
			t.Fatal(err)
		}
		if err := cloud.pingHeartbeatAt(token, now); err != nil {
			t.Fatal(err)
		}
	}

	cloud.checkHeartbeatsAt(now.Add(5 * time.Minute))
	cloud.tick(t.Context())
	if len(*mails) != 1 {
		t.Fatalf("expected 1 grouped alert, got %d: %+v", len(*mails), *mails)
	}
	got := (*mails)[0]
	if got.Subject != "3 heartbeats missed their ping" {
		t.Errorf("subject = %q, want %q", got.Subject, "3 heartbeats missed their ping")
	}
	for _, name := range []string{"billing-sync", "cleanup-job", "invoice-cron"} {
		if !strings.Contains(got.Text, name) {
			t.Errorf("grouped alert text missing %q: %s", name, got.Text)
		}
	}
}

func TestHeartbeatTenantIsolation(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &syncOutbox{}
	cloud := NewCloud(store, NewCounts(database), mails)

	spaceA, err := store.SignIn("alice@alpha.example")
	if err != nil {
		t.Fatal(err)
	}
	spaceB, err := store.SignIn("bob@beta.example")
	if err != nil {
		t.Fatal(err)
	}

	_, tokenA, err := store.CreateHeartbeat(spaceA.ID, "alpha-billing", 60, 60)
	if err != nil {
		t.Fatal(err)
	}
	_, tokenB, err := store.CreateHeartbeat(spaceB.ID, "beta-sync", 60, 60)
	if err != nil {
		t.Fatal(err)
	}

	listA, err := store.ListHeartbeats(spaceA.ID)
	if err != nil || len(listA) != 1 || listA[0].Name != "alpha-billing" {
		t.Fatalf("listA = %+v, err = %v", listA, err)
	}
	listB, err := store.ListHeartbeats(spaceB.ID)
	if err != nil || len(listB) != 1 || listB[0].Name != "beta-sync" {
		t.Fatalf("listB = %+v, err = %v", listB, err)
	}

	if err := store.DeleteHeartbeat(spaceB.ID, "alpha-billing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant delete err = %v, want ErrNotFound", err)
	}
	listAAfter, err := store.ListHeartbeats(spaceA.ID)
	if err != nil || len(listAAfter) != 1 || listAAfter[0].Name != "alpha-billing" {
		t.Fatalf("workspace A heartbeat modified after cross-tenant delete: %+v, err = %v", listAAfter, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := cloud.pingHeartbeatAt(tokenA, now); err != nil {
		t.Fatal(err)
	}
	if err := cloud.pingHeartbeatAt(tokenB, now); err != nil {
		t.Fatal(err)
	}

	cloud.checkHeartbeatsAt(now.Add(5 * time.Minute))
	cloud.tick(t.Context())
	sent := mails.list()
	if len(sent) != 2 {
		t.Fatalf("expected 2 separate workspace alerts, got %d: %+v", len(sent), sent)
	}

	byTo := map[string]Mail{}
	for _, mail := range sent {
		byTo[mail.To] = mail
	}
	mailA, okA := byTo["alice@alpha.example"]
	if !okA {
		t.Fatalf("missing alert for workspace A: %+v", sent)
	}
	if mailA.Subject != "alpha-billing missed its ping" {
		t.Errorf("workspace A subject = %q, want %q", mailA.Subject, "alpha-billing missed its ping")
	}
	if strings.Contains(mailA.Subject, "beta-sync") || strings.Contains(mailA.Text, "beta-sync") || strings.Contains(mailA.Text, "bob@beta.example") {
		t.Errorf("workspace A alert leaked workspace B data: %+v", mailA)
	}

	mailB, okB := byTo["bob@beta.example"]
	if !okB {
		t.Fatalf("missing alert for workspace B: %+v", sent)
	}
	if mailB.Subject != "beta-sync missed its ping" {
		t.Errorf("workspace B subject = %q, want %q", mailB.Subject, "beta-sync missed its ping")
	}
	if strings.Contains(mailB.Subject, "alpha-billing") || strings.Contains(mailB.Text, "alpha-billing") || strings.Contains(mailB.Text, "alice@alpha.example") {
		t.Errorf("workspace B alert leaked workspace A data: %+v", mailB)
	}
}
