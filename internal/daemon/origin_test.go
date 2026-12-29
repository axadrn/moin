package daemon

import "testing"

func TestAppOriginNamesTheFollowedSource(t *testing.T) {
	a := newApps(t.TempDir())
	cases := map[string]struct {
		follow *Follow
		want   string
	}{
		"tag":      {&Follow{Repo: "git@github.com:you/shop.git", Tag: "v*"}, "follows tag v*"},
		"branch":   {&Follow{Repo: "git@github.com:you/shop.git", Branch: "release"}, "follows release"},
		"computer": {nil, "computer"},
	}
	for app, tc := range cases {
		if err := writeState(a.appFile(app), App{Current: 1, Follow: tc.follow}); err != nil {
			t.Fatal(err)
		}
		if got := a.appOrigin(app); got != tc.want {
			t.Errorf("appOrigin(%q) = %q, want %q", app, got, tc.want)
		}
	}
}
