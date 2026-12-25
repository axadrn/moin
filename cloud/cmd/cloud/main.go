package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/routes"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/dotenv"
)

func main() {
	if err := dotenv.Load(".env"); err != nil {
		slog.Error("cannot read .env", "error", err)
		os.Exit(1)
	}
	if len(os.Args) == 2 && os.Args[1] == "preflight" {
		if err := preflight(); err != nil {
			slog.Error("preflight failed, the running cloud server stays", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("cloud server stopped", "error", err)
		os.Exit(1)
	}
}

func preflight() error {
	if _, err := config.Load(); err != nil {
		return err
	}
	if missing := config.Missing(); len(missing) > 0 {
		return fmt.Errorf("cloud.%s.run needs these settings in .env: %s", build.Name, strings.Join(missing, ", "))
	}
	slog.Info("preflight passed")
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	database, err := db.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer database.Close()
	store := service.NewStore(database)
	mail := service.NewMailer(cfg.CloudflareAccountID, cfg.CloudflareAPIToken, cfg.EmailFrom, cfg.CloudflareAPIURL)
	if _, logs := mail.(service.LogMailer); logs && !cfg.Development {
		slog.Warn("no CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN: mails go to the log, not to people")
	}
	cloudService := service.NewCloud(store, service.NewCounts(database), mail, cfg.AppURL)
	if err := cloudService.Load(); err != nil {
		return err
	}
	signIn := service.NewGitHub(cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.GitHubURL, cfg.GitHubAPIURL)
	cloud := handler.NewCloud(store, cloudService, mail, signIn, cfg.AppURL, !cfg.Development)
	if cfg.StripeSecretKey != "" {
		cloud.Stripe = service.NewStripe(service.StripeSettings{
			SecretKey: cfg.StripeSecretKey, WebhookSecret: cfg.StripeWebhookSecret, API: cfg.StripeAPIURL,
			Product: cfg.StripeProduct, Monthly: cfg.StripePriceMonthly, Yearly: cfg.StripePriceYearly,
		})
	} else if !cfg.Development {
		slog.Warn("no STRIPE_SECRET_KEY: nobody can subscribe")
	}
	if cfg.BackupsBucket != "" {
		bucket := service.NewBucket(cfg.BackupsEndpoint, cfg.BackupsBucket, cfg.BackupsAccessKey, cfg.BackupsSecretKey)
		cloud.Backups = service.NewBackups(store, bucket, mail)
	} else if !cfg.Development {
		slog.Warn("no BACKUPS_BUCKET: no server can send a backup")
	}
	api := routes.New(cfg, cloud)
	server := &http.Server{
		Addr: ":" + cfg.Port, Handler: api,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	slog.Info("cloud server starting", "port", cfg.Port, "development", cfg.Development, "url", cfg.AppURL)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	wg.Go(func() { cloudService.Run(ctx) })
	wg.Go(func() { cleanUp(ctx, store) })
	if cloud.Backups != nil {
		wg.Go(func() { cloud.Backups.Run(ctx) })
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}
	shutdown, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shut down HTTP server: %w", err)
	}
	cancel()
	wg.Wait()
	slog.Info("cloud server stopped")
	return nil
}

func cleanUp(ctx context.Context, store *service.Store) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := store.DeleteOld(); err != nil {
			slog.Error("delete old logins and sessions", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
