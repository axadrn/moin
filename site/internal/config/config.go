package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	RenderConfig
	Port string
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
			AppURL:         strings.TrimRight(env("APP_URL", ""), "/"),
			UmamiWebsiteID: env("UMAMI_WEBSITE_ID", ""),
			UmamiHost:      env("UMAMI_HOST", ""),
		},
		Port: env("PORT", "8090"),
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
	if cfg.UmamiHost != "" && !bareHost(cfg.UmamiHost) {
		errs = append(errs, errors.New("UMAMI_HOST must be a bare host name without a scheme or path"))
	}
	if port, err := strconv.Atoi(cfg.Port); err != nil || port < 1 || port > 65535 {
		errs = append(errs, errors.New("PORT must be a number between 1 and 65535"))
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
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

func bareHost(value string) bool {
	if strings.Contains(value, "://") || strings.ContainsAny(value, "/?#@\\; \t\r\n") {
		return false
	}
	parsed, err := url.Parse("https://" + value)
	return err == nil && parsed.Host == value && parsed.Hostname() != "" && parsed.Path == "" && parsed.User == nil
}
