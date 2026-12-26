package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
	} {
		t.Run("secret/"+repo, func(t *testing.T) {
			runs, _ := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
			var out bytes.Buffer
			err := run(context.Background(), []string{"follow", "add", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
			if !errors.Is(err, daemon.ErrRepoWithSecret) || strings.Contains(err.Error()+out.String(), secret) || readFile(t, runs) != "" {
				t.Errorf("%q: %v, out %q, ran %q: want a refusal that never shows it", repo, err, out.String(), readFile(t, runs))
			}
			if shown := shownRepo(repo); strings.Contains(shown, secret) {
				t.Errorf("shownRepo(%q) = %q", repo, shown)
			}
		})
	}
	for _, repo := range []string{
		"ssh://-oProxyCommand=" + secret + "/you/shop",
		"file:///" + secret,
		"not-a-repo",
		"github.com/you/shop",
	} {
		t.Run("malformed/"+repo, func(t *testing.T) {
			runs, _ := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
			var out bytes.Buffer
			err := run(context.Background(), []string{"follow", "add", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
			if !errors.Is(err, daemon.ErrInvalidRepo) || !strings.Contains(err.Error(), "That is not a repo address") || strings.Contains(err.Error(), "password or token") || strings.Contains(err.Error()+out.String(), secret) || readFile(t, runs) != "" {
				t.Errorf("%q: %v, out %q, ran %q: want ErrInvalidRepo without echoing input", repo, err, out.String(), readFile(t, runs))
			}
			if shown := shownRepo(repo); strings.Contains(shown, secret) {
				t.Errorf("shownRepo(%q) = %q", repo, shown)
			}
		})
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

func TestFollowPathFlag(t *testing.T) {
	t.Run("rejects --path with --image", func(t *testing.T) {
		runs, _ := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "add", "--image", "ghcr.io/you/shop:main", "--path", "apps/web", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if err == nil || readFile(t, runs) != "" {
			t.Fatalf("--path with --image: err=%v, ran=%q", err, readFile(t, runs))
		}
	})

	t.Run("rejects invalid --path", func(t *testing.T) {
		runs, _ := fakeServer(t, `{"app":"shop","head":"3f2a9c1"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "add", "--repo", "https://github.com/you/mono.git", "--branch", "main", "--path", "../evil", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if err == nil || readFile(t, runs) != "" {
			t.Fatalf("invalid --path: err=%v, ran=%q", err, readFile(t, runs))
		}
	})

	t.Run("cleans valid --path", func(t *testing.T) {
		_, stdin := fakeServer(t, `{"app":"shop","head":"3f2a9c1","public_key":"ssh-ed25519 AAAA"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "add", "--repo", "https://github.com/you/mono.git", "--branch", "main", "--path", "./apps/web/", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if err != nil {
			t.Fatalf("valid --path failed: %v, out=%s", err, out.String())
		}
		if sent := readFile(t, stdin); !strings.Contains(sent, `"path":"apps/web"`) {
			t.Errorf("payload sent to server = %q, want path apps/web", sent)
		}
	})

	t.Run("shows path in text and json", func(t *testing.T) {
		fakeServer(t, `{"app":"shop","repo":"git@github.com:you/mono.git","branch":"main","path":"apps/web"}`)
		var out bytes.Buffer
		if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("follow show: %v", err)
		}
		if !strings.Contains(out.String(), "the branch main of git@github.com:you/mono.git (path apps/web)") {
			t.Errorf("follow output = %q", out.String())
		}

		out.Reset()
		if err := run(context.Background(), []string{"follow", "--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("follow show --json: %v", err)
		}
		if !strings.Contains(out.String(), `"path": "apps/web"`) && !strings.Contains(out.String(), `"path":"apps/web"`) {
			t.Errorf("follow --json output = %q", out.String())
		}
	})

	t.Run("clears path with dot", func(t *testing.T) {
		_, stdin := fakeServer(t, `{"app":"shop","head":"3f2a9c1","public_key":"ssh-ed25519 AAAA"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "add", "--repo", "https://github.com/you/mono.git", "--branch", "main", "--path", ".", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if err != nil {
			t.Fatalf("--path . failed: %v, out=%s", err, out.String())
		}
		if sent := readFile(t, stdin); !strings.Contains(sent, `"path":"."`) {
			t.Errorf("payload sent to server = %q, want path .", sent)
		}
		if strings.Contains(out.String(), "(path .)") {
			t.Errorf("output showed literal dot path: %q", out.String())
		}
	})

	t.Run("omitted path preserves server path", func(t *testing.T) {
		_, stdin := fakeServer(t, `{"app":"shop","path":"apps/web","head":"3f2a9c1","public_key":"ssh-ed25519 AAAA"}`)
		var out bytes.Buffer
		err := run(context.Background(), []string{"follow", "add", "--repo", "https://github.com/you/mono.git", "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
		if err != nil {
			t.Fatalf("omitted --path failed: %v, out=%s", err, out.String())
		}
		if sent := readFile(t, stdin); strings.Contains(sent, `"path"`) {
			t.Errorf("omitted --path sent path field: %q", sent)
		}
		if !strings.Contains(out.String(), "main (path apps/web)") {
			t.Errorf("output missed preserved path: %q", out.String())
		}
	})
}

func TestFollowRmWithPreviewsKeepsDeployKey(t *testing.T) {
	t.Run("key kept when previews active", func(t *testing.T) {
		fakeServer(t, `{"app":"shop","repo":"git@github.com:you/shop.git","branch":"main","key_kept":true}`)
		var out bytes.Buffer
		if err := run(context.Background(), []string{"follow", "rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("follow rm with previews: %v", err)
		}
		text := out.String()
		if !strings.Contains(text, "Previews still use the deploy key, so keep it.") {
			t.Errorf("follow rm output missing key-kept notice: %q", text)
		}
		if strings.Contains(text, "The deploy key is gone") || strings.Contains(text, "Remove it from the repo") {
			t.Errorf("follow rm with previews told user the deploy key is gone: %q", text)
		}
	})

	t.Run("key removed when previews off", func(t *testing.T) {
		fakeServer(t, `{"app":"shop","repo":"git@github.com:you/shop.git","branch":"main"}`)
		var out bytes.Buffer
		if err := run(context.Background(), []string{"follow", "rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("follow rm without previews: %v", err)
		}
		text := out.String()
		if !strings.Contains(text, "The deploy key is gone") || !strings.Contains(text, "Remove it from the repo too") {
			t.Errorf("follow rm without previews missing removal notice: %q", text)
		}
		if strings.Contains(text, "Previews still use the deploy key") {
			t.Errorf("follow rm without previews mentioned previews: %q", text)
		}
	})
}
