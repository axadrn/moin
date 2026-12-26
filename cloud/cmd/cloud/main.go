package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"filippo.io/age"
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
	if len(os.Args) > 1 {
		runSubcommand(os.Args[1], os.Args[2:])
		return
	}
	if err := run(); err != nil {
		slog.Error("cloud server stopped", "error", err)
		os.Exit(1)
	}
}

func runSubcommand(name string, args []string) {
	var err error
	switch name {
	case "preflight":
		err = preflight()
	case "restore":
		err = restore(args)
	case "restore-check":
		err = restoreCheck(args)
	default:
		err = fmt.Errorf("unknown command %q", name)
	}
	if err == nil {
		return
	}
	if name == "preflight" {
		slog.Error("preflight failed, the running cloud server stays", "error", err)
	} else {
		slog.Error("command failed", "command", name, "error", err)
	}
	os.Exit(1)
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

func restore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	ifMissing := fs.Bool("if-missing", false, "skip restore when the database file already exists")
	ifBackupExists := fs.Bool("if-backup-exists", false, "succeed when no backup exists in the bucket yet")
	keyFile := fs.String("key-file", "", "path to the post-quantum age private key file")
	out := fs.String("out", "", "destination database path (defaults to DATABASE_FILE)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	cfg, err := config.LoadDBBackup()
	if err != nil {
		return err
	}
	dest := cfg.Database
	if *out != "" {
		dest = *out
	}
	if _, err := os.Stat(dest); *ifMissing && err == nil {
		slog.Info("database already exists, skipping restore", "path", dest)
		return nil
	}
	key, err := loadPrivateKey(*keyFile, cfg.KeyFile, cfg.PrivateKey, *ifBackupExists)
	if err != nil {
		return err
	}
	bucket := service.NewBucket(cfg.Endpoint, cfg.Bucket, cfg.AccessKey, cfg.SecretKey)
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(sigCtx, 5*time.Minute)
	defer cancel()
	restored, err := service.RestoreDBBackup(ctx, bucket, key, dest, *ifMissing, *ifBackupExists)
	if err != nil {
		return err
	}
	if restored == "" {
		slog.Info("no database backup in bucket yet, starting fresh")
		return nil
	}
	slog.Info("database restored", "backup", restored, "path", dest)
	return nil
}

func restoreCheck(args []string) error {
	fs := flag.NewFlagSet("restore-check", flag.ContinueOnError)
	keyFile := fs.String("key-file", "", "path to the post-quantum age private key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	cfg, err := config.LoadDBBackup()
	if err != nil {
		return err
	}
	key, err := loadPrivateKey(*keyFile, cfg.KeyFile, cfg.PrivateKey, false)
	if err != nil {
		return err
	}
	bucket := service.NewBucket(cfg.Endpoint, cfg.Bucket, cfg.AccessKey, cfg.SecretKey)
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(sigCtx, 5*time.Minute)
	defer cancel()
	result, err := service.RestoreCheckDBBackup(ctx, bucket, key)
	if err != nil {
		return err
	}
	slog.Info("restore check passed", "backup", result.Key, "workspaces", result.Workspaces)
	fmt.Println(result.Workspaces)
	return nil
}

func loadPrivateKey(flagFile, envFile, envKey string, allowMissing bool) (age.Identity, error) {
	path := flagFile
	if path == "" {
		path = envFile
	}
	raw := envKey
	if path != "" {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read backup key file: %w", err)
		}
		raw = string(body)
	}
	if strings.TrimSpace(raw) == "" {
		if allowMissing {
			return nil, nil
		}
		return nil, errors.New("set --key-file, DB_BACKUP_KEY_FILE, or DB_BACKUP_PRIVATE_KEY")
	}
	return service.ParseDBBackupKey(raw)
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
	mail, err := service.NewMailer(cfg.CloudflareAccountID, cfg.CloudflareAPIToken, cfg.EmailFrom, cfg.CloudflareAPIURL, cfg.Development)
	if err != nil {
		return err
	}
	cloudService := service.NewCloud(store, service.NewCounts(database), mail)
	if err := cloudService.Load(); err != nil {
		return err
	}
	signIn := service.NewGitHub(cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.GitHubURL, cfg.GitHubAPIURL)
	cloud := handler.NewCloud(store, cloudService, mail, signIn, cfg.AppURL, !cfg.Development)
	configureBilling(cfg, cloud)
	configureBackups(cfg, store, mail, cloud)
	dbBackup, err := configureDBBackup(cfg)
	if err != nil {
		return err
	}
	api := routes.New(cfg, cloud)
	server := &http.Server{
		Addr: ":" + cfg.Port, Handler: api,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	slog.Info("cloud server starting", "port", cfg.Port, "development", cfg.Development, "url", cfg.AppURL)

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workersCtx, cancelWorkers := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() {
		cancelWorkers()
		wg.Wait()
	}()
	wg.Go(func() { cloudService.Run(workersCtx) })
	wg.Go(func() { cleanUp(workersCtx, store) })
	if cloud.Backups != nil {
		wg.Go(func() { cloud.Backups.Run(workersCtx) })
	}
	if dbBackup != nil {
		wg.Go(func() { dbBackup.Run(workersCtx) })
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-sigCtx.Done():
	}
	shutdown, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdown); err != nil {
		return fmt.Errorf("shut down HTTP server: %w", err)
	}
	cancelWorkers()
	wg.Wait()
	slog.Info("cloud server stopped")
	return nil
}

func configureBilling(cfg *config.Config, cloud *handler.Cloud) {
	if cfg.StripeSecretKey == "" {
		if !cfg.Development {
			slog.Warn("no STRIPE_SECRET_KEY: billing is off")
		}
		return
	}
	cloud.Stripe = service.NewStripe(service.StripeSettings{
		SecretKey: cfg.StripeSecretKey, WebhookSecret: cfg.StripeWebhookSecret, API: cfg.StripeAPIURL,
		Product: cfg.StripeProduct, Monthly: cfg.StripePriceMonthly, Yearly: cfg.StripePriceYearly,
	})
}

func configureBackups(cfg *config.Config, store *service.Store, mail service.Mailer, cloud *handler.Cloud) {
	if cfg.BackupsBucket == "" {
		if !cfg.Development {
			slog.Warn("no BACKUPS_BUCKET: app backups are off")
		}
		return
	}
	bucket := service.NewBucket(cfg.BackupsEndpoint, cfg.BackupsBucket, cfg.BackupsAccessKey, cfg.BackupsSecretKey)
	cloud.Backups = service.NewBackups(store, bucket, mail)
}

func configureDBBackup(cfg *config.Config) (*service.DBBackup, error) {
	if cfg.DBBackupBucket == "" {
		if !cfg.Development {
			slog.Warn("no DB_BACKUP_BUCKET: cloud database backups are off")
		}
		return nil, nil
	}
	bucket := service.NewBucket(cfg.DBBackupEndpoint, cfg.DBBackupBucket, cfg.DBBackupAccessKey, cfg.DBBackupSecretKey)
	return service.NewDBBackup(cfg.Database, bucket, cfg.DBBackupPublicKey, cfg.DBBackupInterval)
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
