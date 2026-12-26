package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/build"
)

type Config struct {
	RenderConfig
	Port       string
	StatusHost string

	Database            string
	EmailFrom           string
	CloudflareAccountID string
	CloudflareAPIToken  string
	CloudflareAPIURL    string
	GitHubClientID      string
	GitHubClientSecret  string
	GitHubURL           string
	GitHubAPIURL        string
	StripeSecretKey     string
	StripeWebhookSecret string
	StripeProduct       string
	StripePriceMonthly  string
	StripePriceYearly   string
	StripeAPIURL        string
	BackupsEndpoint     string
	BackupsBucket       string
	BackupsAccessKey    string
	BackupsSecretKey    string
	DBBackupEndpoint    string
	DBBackupBucket      string
	DBBackupAccessKey   string
	DBBackupSecretKey   string
	DBBackupPublicKey   string
	DBBackupInterval    time.Duration
}

type DBBackupConfig struct {
	Database   string
	Endpoint   string
	Bucket     string
	AccessKey  string
	SecretKey  string
	KeyFile    string
	PrivateKey string
}

type RenderConfig struct {
	AppURL      string
	Development bool
}

func Load() (*Config, error) {
	cfg := &Config{
		RenderConfig: RenderConfig{
			AppURL: env("APP_URL", ""),
		},
		Port:                env("PORT", "8090"),
		StatusHost:          strings.ToLower(env("STATUS_HOST", "")),
		Database:            env("DATABASE_FILE", "data/cloud.db"),
		EmailFrom:           env("EMAIL_FROM", "noreply@example.com"),
		CloudflareAccountID: env("CLOUDFLARE_ACCOUNT_ID", ""),
		CloudflareAPIToken:  env("CLOUDFLARE_API_TOKEN", ""),
		CloudflareAPIURL:    env("CLOUDFLARE_API_URL", "https://api.cloudflare.com/client/v4"),
		GitHubClientID:      env("GITHUB_APP_CLIENT_ID", ""),
		GitHubClientSecret:  env("GITHUB_APP_CLIENT_SECRET", ""),
		GitHubURL:           env("GITHUB_URL", "https://github.com"),
		GitHubAPIURL:        env("GITHUB_API_URL", "https://api.github.com"),
		StripeSecretKey:     env("STRIPE_SECRET_KEY", ""),
		StripeWebhookSecret: env("STRIPE_WEBHOOK_SECRET", ""),
		StripeProduct:       env("STRIPE_PRODUCT_ID_PRO", ""),
		StripePriceMonthly:  env("STRIPE_PRICE_ID_PRO_MONTHLY", ""),
		StripePriceYearly:   env("STRIPE_PRICE_ID_PRO_YEARLY", ""),
		StripeAPIURL:        env("STRIPE_API_URL", "https://api.stripe.com"),
		BackupsEndpoint:     env("BACKUPS_ENDPOINT", ""),
		BackupsBucket:       env("BACKUPS_BUCKET", ""),
		BackupsAccessKey:    env("BACKUPS_ACCESS_KEY", ""),
		BackupsSecretKey:    env("BACKUPS_SECRET_KEY", ""),
		DBBackupEndpoint:    env("DB_BACKUP_ENDPOINT", ""),
		DBBackupBucket:      env("DB_BACKUP_BUCKET", ""),
		DBBackupAccessKey:   env("DB_BACKUP_ACCESS_KEY", ""),
		DBBackupSecretKey:   env("DB_BACKUP_SECRET_KEY", ""),
		DBBackupPublicKey:   env("DB_BACKUP_PUBLIC_KEY", ""),
		DBBackupInterval:    5 * time.Minute,
	}
	var errs []error
	if raw := env("DB_BACKUP_INTERVAL", ""); raw != "" {
		interval, err := time.ParseDuration(raw)
		if err != nil || interval <= 0 {
			errs = append(errs, errors.New("DB_BACKUP_INTERVAL must be a positive duration like 5m"))
		} else {
			cfg.DBBackupInterval = interval
		}
	}
	switch env("APP_ENV", "") {
	case "development":
		cfg.Development = true
	case "production":
	default:
		errs = append(errs, errors.New(`APP_ENV must be "development" or "production"`))
	}
	if !absoluteURL(cfg.AppURL) {
		errs = append(errs, errors.New("APP_URL must be an absolute HTTP or HTTPS URL"))
	} else if cfg.StatusHost == "" {
		cfg.StatusHost = build.StatusHost(cfg.AppURL)
	}
	if partial(cfg.CloudflareAccountID, cfg.CloudflareAPIToken) {
		errs = append(errs, errors.New("mail needs both CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN, or neither"))
	}
	if partial(cfg.GitHubClientID, cfg.GitHubClientSecret) {
		errs = append(errs, errors.New("GitHub sign-in needs both GITHUB_APP_CLIENT_ID and GITHUB_APP_CLIENT_SECRET, or neither"))
	}
	if partial(cfg.StripeSecretKey, cfg.StripeWebhookSecret, cfg.StripeProduct, cfg.StripePriceMonthly, cfg.StripePriceYearly) {
		errs = append(errs, errors.New("billing needs all of STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET, STRIPE_PRODUCT_ID_PRO, STRIPE_PRICE_ID_PRO_MONTHLY and STRIPE_PRICE_ID_PRO_YEARLY, or none"))
	}
	if partial(cfg.BackupsEndpoint, cfg.BackupsBucket, cfg.BackupsAccessKey, cfg.BackupsSecretKey) {
		errs = append(errs, errors.New("backups need all of BACKUPS_ENDPOINT, BACKUPS_BUCKET, BACKUPS_ACCESS_KEY and BACKUPS_SECRET_KEY, or none"))
	}
	if cfg.BackupsEndpoint != "" && !absoluteURL(cfg.BackupsEndpoint) {
		errs = append(errs, errors.New("BACKUPS_ENDPOINT must be an absolute HTTP or HTTPS URL"))
	}
	if partial(cfg.DBBackupEndpoint, cfg.DBBackupBucket, cfg.DBBackupAccessKey, cfg.DBBackupSecretKey, cfg.DBBackupPublicKey) {
		errs = append(errs, errors.New("database backups need all of DB_BACKUP_ENDPOINT, DB_BACKUP_BUCKET, DB_BACKUP_ACCESS_KEY, DB_BACKUP_SECRET_KEY and DB_BACKUP_PUBLIC_KEY, or none"))
	}
	if cfg.DBBackupEndpoint != "" && !absoluteURL(cfg.DBBackupEndpoint) {
		errs = append(errs, errors.New("DB_BACKUP_ENDPOINT must be an absolute HTTP or HTTPS URL"))
	}
	if cfg.DBBackupPublicKey != "" {
		if _, err := age.ParseHybridRecipient(cfg.DBBackupPublicKey); err != nil {
			errs = append(errs, errors.New("DB_BACKUP_PUBLIC_KEY must be a post-quantum age public key (age1pq1...)"))
		}
	}
	if port, err := strconv.Atoi(cfg.Port); err != nil || port < 1 || port > 65535 {
		errs = append(errs, errors.New("PORT must be a number between 1 and 65535"))
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

var Needed = []string{
	"EMAIL_FROM", "CLOUDFLARE_ACCOUNT_ID", "CLOUDFLARE_API_TOKEN",
	"GITHUB_APP_CLIENT_ID", "GITHUB_APP_CLIENT_SECRET",
	"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET", "STRIPE_PRODUCT_ID_PRO", "STRIPE_PRICE_ID_PRO_MONTHLY", "STRIPE_PRICE_ID_PRO_YEARLY",
	"BACKUPS_ENDPOINT", "BACKUPS_BUCKET", "BACKUPS_ACCESS_KEY", "BACKUPS_SECRET_KEY",
	"DB_BACKUP_ENDPOINT", "DB_BACKUP_BUCKET", "DB_BACKUP_ACCESS_KEY", "DB_BACKUP_SECRET_KEY", "DB_BACKUP_PUBLIC_KEY",
}

func LoadDBBackup() (DBBackupConfig, error) {
	cfg := DBBackupConfig{
		Database:   env("DATABASE_FILE", "data/cloud.db"),
		Endpoint:   env("DB_BACKUP_ENDPOINT", ""),
		Bucket:     env("DB_BACKUP_BUCKET", ""),
		AccessKey:  env("DB_BACKUP_ACCESS_KEY", ""),
		SecretKey:  env("DB_BACKUP_SECRET_KEY", ""),
		KeyFile:    env("DB_BACKUP_KEY_FILE", ""),
		PrivateKey: env("DB_BACKUP_PRIVATE_KEY", ""),
	}
	var errs []error
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		errs = append(errs, errors.New("database backup needs DB_BACKUP_ENDPOINT, DB_BACKUP_BUCKET, DB_BACKUP_ACCESS_KEY and DB_BACKUP_SECRET_KEY"))
	}
	if cfg.Endpoint != "" && !absoluteURL(cfg.Endpoint) {
		errs = append(errs, errors.New("DB_BACKUP_ENDPOINT must be an absolute HTTP or HTTPS URL"))
	}
	if len(errs) > 0 {
		return DBBackupConfig{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

func Missing() []string {
	var missing []string
	for _, key := range Needed {
		if env(key, "") == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func partial(values ...string) bool {
	return slices.Contains(values, "") && slices.ContainsFunc(values, func(v string) bool { return v != "" })
}

func absoluteURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}
