package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

type Config struct {
	RenderConfig
	Port string

	Database            string
	EmailFrom           string
	CloudflareAccountID string
	CloudflareAPIToken  string
	CloudflareAPIURL    string
	GitHubClientID      string
	GitHubClientSecret  string
	GitHubURL           string
	GitHubAPIURL        string
	KnocksWorkspace     string
	KnocksServer        string
	StripeSecretKey     string
	StripeWebhookSecret string
	StripeProduct       string
	StripePriceMonthly  string
	StripePriceYearly   string
	StripeAPIURL        string
	CopiesEndpoint      string
	CopiesBucket        string
	CopiesAccessKey     string
	CopiesSecretKey     string
}

type RenderConfig struct {
	AppURL         string
	Development    bool
	UmamiWebsiteID string
	UmamiHost      string
}

func Load() (*Config, error) {
	cfg := &Config{
		RenderConfig: RenderConfig{
			AppURL:         env("APP_URL", ""),
			UmamiWebsiteID: env("UMAMI_WEBSITE_ID", ""),
			UmamiHost:      env("UMAMI_HOST", ""),
		},
		Port:                env("PORT", "8090"),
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
		CopiesEndpoint:      env("COPIES_ENDPOINT", ""),
		CopiesBucket:        env("COPIES_BUCKET", ""),
		CopiesAccessKey:     env("COPIES_ACCESS_KEY", ""),
		CopiesSecretKey:     env("COPIES_SECRET_KEY", ""),
	}
	var errs []error
	switch env("APP_ENV", "") {
	case "development":
		cfg.Development = true
	case "production":
	default:
		errs = append(errs, errors.New(`APP_ENV must be "development" or "production"`))
	}
	if !absoluteURL(cfg.AppURL) {
		errs = append(errs, errors.New("APP_URL must be an absolute HTTP or HTTPS URL"))
	}
	if (cfg.CloudflareAccountID == "") != (cfg.CloudflareAPIToken == "") {
		errs = append(errs, errors.New("mail needs both CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN, or neither for mail in the log"))
	}
	if (cfg.GitHubClientID == "") != (cfg.GitHubClientSecret == "") {
		errs = append(errs, errors.New("GitHub sign-in needs both GITHUB_APP_CLIENT_ID and GITHUB_APP_CLIENT_SECRET, or neither"))
	}
	stripe := []string{cfg.StripeSecretKey, cfg.StripeWebhookSecret, cfg.StripeProduct, cfg.StripePriceMonthly, cfg.StripePriceYearly}
	if slices.Contains(stripe, "") && slices.ContainsFunc(stripe, func(value string) bool { return value != "" }) {
		errs = append(errs, errors.New("billing needs all of STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET, STRIPE_PRODUCT_ID_PRO, STRIPE_PRICE_ID_PRO_MONTHLY and STRIPE_PRICE_ID_PRO_YEARLY, or none"))
	}
	bucket := []string{cfg.CopiesEndpoint, cfg.CopiesBucket, cfg.CopiesAccessKey, cfg.CopiesSecretKey}
	if slices.Contains(bucket, "") && slices.ContainsFunc(bucket, func(value string) bool { return value != "" }) {
		errs = append(errs, errors.New("copies need all of COPIES_ENDPOINT, COPIES_BUCKET, COPIES_ACCESS_KEY and COPIES_SECRET_KEY, or none"))
	}
	if cfg.CopiesEndpoint != "" && !absoluteURL(cfg.CopiesEndpoint) {
		errs = append(errs, errors.New("COPIES_ENDPOINT must be an absolute HTTP or HTTPS URL"))
	}
	if knocks := env("KNOCKS_SERVER", ""); knocks != "" {
		var found bool
		cfg.KnocksWorkspace, cfg.KnocksServer, found = strings.Cut(knocks, "/")
		if !found || cfg.KnocksWorkspace == "" || cfg.KnocksServer == "" {
			errs = append(errs, errors.New("KNOCKS_SERVER must be a workspace id and a server name, like 3f9c/my-server"))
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
	"COPIES_ENDPOINT", "COPIES_BUCKET", "COPIES_ACCESS_KEY", "COPIES_SECRET_KEY",
	"LITESTREAM_ENDPOINT", "LITESTREAM_BUCKET", "LITESTREAM_ACCESS_KEY_ID", "LITESTREAM_SECRET_ACCESS_KEY",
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

func absoluteURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}
