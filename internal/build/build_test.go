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
		Version = "v1.0.0"
		t.Setenv("MOIN_CLOUD_URL", "http://localhost:8090/")
		if got := CloudURL(); got != "https://cloud.moin.run" {
			t.Errorf("CloudURL() = %q, want %q", got, "https://cloud.moin.run")
		}
	})
}

func TestStatusHost(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://cloud.moin.run", "status.moin.run"},
		{"https://cloud.moin.run/", "status.moin.run"},
		{"https://cloud.example.com", "status.example.com"},
		{"https://CLOUD.EXAMPLE.COM/api", "status.example.com"},
		{"https://cloud.example.com:8443", "status.example.com"},
		{"https://cloud.", ""},
		{"https://mycloud.example.com", ""},
		{"https://api.example.com", ""},
		{"http://localhost:8090/", ""},
		{"", ""},
		{"://bad", ""},
	}
	for _, tc := range cases {
		if got := StatusHost(tc.base); got != tc.want {
			t.Errorf("StatusHost(%q) = %q, want %q", tc.base, got, tc.want)
		}
	}
}

func TestStatusPageURL(t *testing.T) {
	cases := []struct {
		base string
		slug string
		want string
	}{
		{"https://cloud.moin.run", "my-app", "https://status.moin.run/my-app"},
		{"https://cloud.example.com/", "my-app", "https://status.example.com/my-app"},
		{"https://CLOUD.EXAMPLE.COM", "my-app", "https://status.example.com/my-app"},
		{"http://localhost:8090/", "my-app", "http://localhost:8090/s/my-app"},
		{"https://api.example.com", "my-app", "https://api.example.com/s/my-app"},
		{"https://cloud.moin.run", "a b/c", "https://status.moin.run/a%20b%2Fc"},
		{"http://localhost:8090", "a b/c", "http://localhost:8090/s/a%20b%2Fc"},
		{"", "my-app", "/s/my-app"},
	}
	for _, tc := range cases {
		if got := StatusPageURL(tc.base, tc.slug); got != tc.want {
			t.Errorf("StatusPageURL(%q, %q) = %q, want %q", tc.base, tc.slug, got, tc.want)
		}
	}
}
