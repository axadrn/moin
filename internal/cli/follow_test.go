package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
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
		"not-a-repo",
		"github.com/you/shop",
	} {
		if shown := shownRepo(repo); strings.Contains(shown, secret) {
			t.Errorf("shownRepo(%q) = %q", repo, shown)
		}
	}
	t.Run("list hides secret", func(t *testing.T) {
		fakeServer(t, `{"app":"shop","repo":"https://ada:`+secret+`@github.com/you/shop.git","branch":"main"}`)
		var out bytes.Buffer
		if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("the list: %v, %s", err, out.String())
		}
		if strings.Contains(out.String(), secret) {
			t.Fatalf("the list leaked secret: %s", out.String())
		}
		var list []appFollow
		if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || list[0].Repo != "<hidden: it held a password or token>" {
			t.Errorf("the list: %v, %s", err, out.String())
		}
	})
}

func TestFollowListShowsPathHintAndRejectsMutations(t *testing.T) {
	fakeServer(t, `{"app":"shop","repo":"git@github.com:you/mono.git","branch":"main","path":"apps/web"}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("follow show: %v", err)
	}
	for _, want := range []string{
		"the branch main of git@github.com:you/mono.git (folder apps/web)",
		"Edit follow in moin.yml and run",
		"moin app deploy",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("follow output = %q, missing %q", out.String(), want)
		}
	}

	out.Reset()
	if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("follow show --json: %v", err)
	}
	if !strings.Contains(out.String(), `"path": "apps/web"`) && !strings.Contains(out.String(), `"path":"apps/web"`) {
		t.Errorf("follow --json output = %q", out.String())
	}

	for _, args := range [][]string{
		{"follow", "add", "--repo", "git@github.com:you/shop.git", "--branch", "main", "--app", "shop", "--server", "prod"},
		{"follow", "rm", "--app", "shop", "--server", "prod", "--yes"},
	} {
		if err := run(context.Background(), args, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Errorf("moin %s: want error for removed mutation action", strings.Join(args, " "))
		}
	}
}
