package daemon

import "testing"

func TestAppOrigin(t *testing.T) {
	a := newApps(t.TempDir())

	if err := writeState(a.appFile("image-app"), App{
		Current: 1,
		Follow:  &Follow{Image: "ghcr.io/you/shop:main"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("branch-app"), App{
		Current: 1,
		Follow:  &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("catalog-app"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("computer-app"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("follow-over-catalog"), App{
		Current: 1,
		Follow:  &Follow{Repo: "git@github.com:you/shop.git", Branch: "release"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("follow-image-over-catalog"), App{
		Current: 1,
		Follow:  &Follow{Image: "ghcr.io/you/umami:latest"},
	}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		app    string
		record DeployRecord
		want   string
	}{
		{
			name:   "follows image",
			app:    "image-app",
			record: DeployRecord{Number: 1, Image: "ghcr.io/you/shop:main"},
			want:   "follows ghcr.io/you/shop:main",
		},
		{
			name:   "follows branch",
			app:    "branch-app",
			record: DeployRecord{Number: 1, Commit: "0123456789abcdef0123456789abcdef01234567"},
			want:   "follows main",
		},
		{
			name:   "catalog",
			app:    "catalog-app",
			record: DeployRecord{Number: 1, Catalog: "umami"},
			want:   "catalog",
		},
		{
			name:   "computer",
			app:    "computer-app",
			record: DeployRecord{Number: 1, Commit: "0123456789abcdef0123456789abcdef01234567"},
			want:   "computer",
		},
		{
			name:   "active branch follow overrides catalog",
			app:    "follow-over-catalog",
			record: DeployRecord{Number: 1, Catalog: "umami"},
			want:   "follows release",
		},
		{
			name:   "active image follow overrides catalog",
			app:    "follow-image-over-catalog",
			record: DeployRecord{Number: 1, Catalog: "umami"},
			want:   "follows ghcr.io/you/umami:latest",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := a.appOrigin(tc.app, tc.record); got != tc.want {
				t.Errorf("appOrigin(%q) = %q, want %q", tc.app, got, tc.want)
			}
		})
	}
}
