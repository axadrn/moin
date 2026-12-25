package build

import "testing"

func TestCloudURL(t *testing.T) {
	orig := Version
	t.Cleanup(func() { Version = orig })

	t.Run("dev default", func(t *testing.T) {
		Version = "dev"
		t.Setenv("MOIN_CLOUD_URL", "")
		if got := CloudURL(); got != "https://cloud.moin.run" {
			t.Errorf("CloudURL() = %q, want %q", got, "https://cloud.moin.run")
		}
	})

	t.Run("dev override trims trailing slash", func(t *testing.T) {
		Version = "dev"
		t.Setenv("MOIN_CLOUD_URL", "http://localhost:8090/")
		if got := CloudURL(); got != "http://localhost:8090" {
			t.Errorf("CloudURL() = %q, want %q", got, "http://localhost:8090")
		}
	})

	t.Run("release ignores MOIN_CLOUD_URL", func(t *testing.T) {
		Version = "v1.0.0-beta.53"
		t.Setenv("MOIN_CLOUD_URL", "http://localhost:8090/")
		if got := CloudURL(); got != "https://cloud.moin.run" {
			t.Errorf("CloudURL() = %q, want %q", got, "https://cloud.moin.run")
		}
	})
}
