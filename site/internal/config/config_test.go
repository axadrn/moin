package config

import "testing"

func TestLoadTrimsTrailingSlashFromAppURL(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("APP_URL", "https://moin.run///")
	t.Setenv("PORT", "8090")
	t.Setenv("UMAMI_HOST", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.AppURL != "https://moin.run" {
		t.Errorf("AppURL = %q, want %q", cfg.AppURL, "https://moin.run")
	}
}

func TestLoadValidatesUmamiHost(t *testing.T) {
	for _, valid := range []string{"", "umami.example.com", "umami.example.com:8443"} {
		t.Run("accept_"+valid, func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("APP_URL", "https://moin.run")
			t.Setenv("PORT", "8090")
			t.Setenv("UMAMI_HOST", valid)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() rejected valid UMAMI_HOST %q: %v", valid, err)
			}
			if cfg.UmamiHost != valid {
				t.Errorf("UmamiHost = %q, want %q", cfg.UmamiHost, valid)
			}
		})
	}

	for _, invalid := range []string{
		"https://umami.example.com",
		"http://umami.example.com",
		"umami.example.com/",
		"umami.example.com/script.js",
		"umami.example.com; script-src 'unsafe-inline'",
		"user@umami.example.com",
		"umami.example.com?x=1",
	} {
		t.Run("reject_"+invalid, func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("APP_URL", "https://moin.run")
			t.Setenv("PORT", "8090")
			t.Setenv("UMAMI_HOST", invalid)

			if _, err := Load(); err == nil {
				t.Errorf("Load() accepted invalid UMAMI_HOST %q", invalid)
			}
		})
	}
}
