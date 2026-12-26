package config

import (
	"testing"
	"time"

	"filippo.io/age"
)

func TestDBBackupConfigValidation(t *testing.T) {
	pqKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	x25519Key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}

	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("APP_ENV", "production")
		t.Setenv("APP_URL", "https://cloud.example.com")
		for _, k := range []string{
			"DB_BACKUP_ENDPOINT", "DB_BACKUP_BUCKET", "DB_BACKUP_ACCESS_KEY",
			"DB_BACKUP_SECRET_KEY", "DB_BACKUP_PUBLIC_KEY", "DB_BACKUP_INTERVAL",
		} {
			t.Setenv(k, "")
		}
	}

	t.Run("valid full config", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("DB_BACKUP_ENDPOINT", "https://r2.example.com")
		t.Setenv("DB_BACKUP_BUCKET", "cloud-db")
		t.Setenv("DB_BACKUP_ACCESS_KEY", "ak")
		t.Setenv("DB_BACKUP_SECRET_KEY", "sk")
		t.Setenv("DB_BACKUP_PUBLIC_KEY", pqKey.Recipient().String())
		t.Setenv("DB_BACKUP_INTERVAL", "2m")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.DBBackupInterval != 2*time.Minute {
			t.Fatalf("DBBackupInterval = %v, want 2m", cfg.DBBackupInterval)
		}
	})

	t.Run("partial config rejected", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("DB_BACKUP_BUCKET", "cloud-db")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for partial DB_BACKUP_* config")
		}
	})

	t.Run("non-pq public key rejected", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("DB_BACKUP_ENDPOINT", "https://r2.example.com")
		t.Setenv("DB_BACKUP_BUCKET", "cloud-db")
		t.Setenv("DB_BACKUP_ACCESS_KEY", "ak")
		t.Setenv("DB_BACKUP_SECRET_KEY", "sk")
		t.Setenv("DB_BACKUP_PUBLIC_KEY", x25519Key.Recipient().String())
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-post-quantum public key")
		}
	})

	t.Run("invalid interval rejected", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("DB_BACKUP_INTERVAL", "-1m")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for negative DB_BACKUP_INTERVAL")
		}
	})

	t.Run("LoadDBBackup standalone without APP_ENV", func(t *testing.T) {
		t.Setenv("APP_ENV", "")
		t.Setenv("APP_URL", "")
		t.Setenv("DB_BACKUP_ENDPOINT", "https://r2.example.com")
		t.Setenv("DB_BACKUP_BUCKET", "cloud-db")
		t.Setenv("DB_BACKUP_ACCESS_KEY", "ak")
		t.Setenv("DB_BACKUP_SECRET_KEY", "sk")
		t.Setenv("DB_BACKUP_PRIVATE_KEY", pqKey.String())

		cfg, err := LoadDBBackup()
		if err != nil {
			t.Fatalf("LoadDBBackup() error = %v", err)
		}
		if cfg.Bucket != "cloud-db" || cfg.PrivateKey != pqKey.String() {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})
}

func TestStatusHostConfig(t *testing.T) {
	t.Run("derived from cloud AppURL", func(t *testing.T) {
		t.Setenv("APP_ENV", "production")
		t.Setenv("APP_URL", "https://cloud.moin.run")
		t.Setenv("STATUS_HOST", "")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StatusHost != "status.moin.run" {
			t.Errorf("StatusHost = %q, want status.moin.run", cfg.StatusHost)
		}
	})

	t.Run("explicit override", func(t *testing.T) {
		t.Setenv("APP_ENV", "production")
		t.Setenv("APP_URL", "https://cloud.moin.run")
		t.Setenv("STATUS_HOST", "STATUS.Example.COM")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StatusHost != "status.example.com" {
			t.Errorf("StatusHost = %q, want status.example.com", cfg.StatusHost)
		}
	})

	t.Run("non-cloud AppURL leaves empty", func(t *testing.T) {
		t.Setenv("APP_ENV", "development")
		t.Setenv("APP_URL", "http://localhost:8090")
		t.Setenv("STATUS_HOST", "")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StatusHost != "" {
			t.Errorf("StatusHost = %q, want empty", cfg.StatusHost)
		}
	})
}
