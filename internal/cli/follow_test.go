package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func TestRepoNeverShowsAToken(t *testing.T) {
	const secret = "s3cret"
	for _, repo := range []string{
		"https://ada:" + secret + "@github.com/you/shop.git",
		"https://" + secret + "@github.com/you/shop",
		"HTTPS://ada:p@" + secret + "@github.com/you/shop.git",
		"https://ada:" + secret + "@git.example.com:8443/you/shop",
		"https://ada:" + secret + "@github.com/",
		"ssh://git:" + secret + "@git.example.com/you/shop.git",
		"ssh://:" + secret + "@git.example.com/you/shop.git",
		"https://ada:p%zz" + secret + "@github.com/you/shop",
		"https://ada:p^" + secret + "@github.com/you/shop",
		"https://ada:p#" + secret + "@github.com/you/shop",
		"https://ada:1234#" + secret + "@github.com/you/shop",
		"https://" + secret + "?x@github.com/you/shop",
		"https://github.com/you/shop?" + secret,
		"https://github.com/you/shop#" + secret,
		"git:" + secret + "@github.com:you/shop.git",
		"  https://ada:" + secret + "@github.com/you/shop",
		"//" + secret + "@github.com/you/shop",
		"https://ada:" + secret + "@[2001:db8::1]/you/shop.git",
		"ssh://-oProxyCommand=" + secret + "/you/shop",
		"file:///" + secret,
	} {
		runs, _ := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "set", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if !errors.Is(err, daemon.ErrRepoWithSecret) || strings.Contains(err.Error()+out.String(), secret) || readFile(t, runs) != "" {
			t.Errorf("%q: %v, out %q, ran %q: want a refusal that never shows it", repo, err, out.String(), readFile(t, runs))
		}
		if shown := shownRepo(repo); strings.Contains(shown, secret) {
			t.Errorf("shownRepo(%q) = %q", repo, shown)
		}
	}
	for repo, want := range map[string]string{
		"https://github.com/you/shop":             "git@github.com:you/shop.git",
		" https://github.com/you/shop.git/ ":      "git@github.com:you/shop.git",
		"https://git.example.com:8443/you/shop":   "git@git.example.com:you/shop.git",
		"https://[2001:db8::1]/you/shop.git":      "git@[2001:db8::1]:you/shop.git",
		"ssh://git@git.example.com:2222/you/shop": "ssh://git@git.example.com:2222/you/shop",
		"git@github.com:you/shop.git":             "git@github.com:you/shop.git",
		"git@[2001:db8::1]:you/shop.git":          "git@[2001:db8::1]:you/shop.git",
	} {
		_, stdin := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
		if err := run(context.Background(), []string{"follow", "set", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
			t.Errorf("%q: %v", repo, err)
		}
		if got := readFile(t, stdin); !strings.Contains(got, `"repo":"`+want+`"`) {
			t.Errorf("%q: the server read %s, want %s", repo, got, want)
		}
	}
	fakeServer(t, `{"app":"shop","repo":"https://ada:`+secret+`@github.com/you/shop.git","branch":"main"}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || strings.Contains(out.String(), secret) || !strings.Contains(out.String(), "<hidden: it held a password or token>") {
		t.Errorf("the list: %v, %s", err, out.String())
	}
}
