package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

// TestFollowSetBranch: the repo and the branch go to the server, the
// repo by its SSH address, and the server reads the branch once.
func TestFollowSetBranch(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","repo":"git@github.com:you/shop.git","branch":"main","public_key":"ssh-ed25519 AAAA","head":"3f2a9c1e0b4d"}`)
	var out bytes.Buffer
	if err := follow(context.Background(), []string{"set", "--repo", "https://github.com/you/shop", "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); !strings.Contains(got, `"repo":"git@github.com:you/shop.git"`) || !strings.Contains(got, `"branch":"main"`) {
		t.Errorf("the server read %q", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here follow set shop") || !strings.Contains(ran, "here follow check shop") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "shop follows main. It deploys 3f2a9c1") || !strings.Contains(out.String(), "ssh-ed25519 AAAA") {
		t.Errorf("out = %q", out.String())
	}
}

// TestFollowSetImage: the image goes to the server, and it pulls it once.
func TestFollowSetImage(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","image":"ghcr.io/you/shop:main","head":"sha256:9b1c2d3e4f5a6b7c"}`)
	var out bytes.Buffer
	if err := follow(context.Background(), []string{"--app", "shop", "set", "--image", "ghcr.io/you/shop:main", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); !strings.Contains(got, `"image":"ghcr.io/you/shop:main"`) {
		t.Errorf("the server read %q", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here follow set shop") || !strings.Contains(ran, "here follow check shop") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "shop follows ghcr.io/you/shop:main") {
		t.Errorf("out = %q", out.String())
	}
}

// TestFollowSetNeedsItWrittenOut: the repo and the branch both, or the
// image, never both. There is no default branch. It stops before any
// server, with placeholders only.
func TestFollowSetNeedsItWrittenOut(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for args, want := range map[string]string{
		"set --repo git@github.com:you/shop.git --app shop --server prod":          "needs --repo and --branch, or --image",
		"set --branch main --app shop --server prod":                               "needs --repo and --branch, or --image",
		"set --app shop --server prod":                                             "needs --repo and --branch, or --image",
		"set --image ghcr.io/you/shop:main --branch main --app shop --server prod": "not both",
	} {
		err := follow(context.Background(), strings.Fields(args), strings.NewReader(""), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "`moin follow set --repo <url> --branch <name> --app <app> --server <server>`") || strings.Contains(err.Error(), "you/shop") {
			t.Errorf("%s: %v, want %q and the command to type", args, err, want)
		}
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
	err := follow(context.Background(), []string{"set", "--repo", "git@github.com:you/shop.git", "--branch", "main", "--app", "shop"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "moin follow set --app shop --server <server> --branch <name> --repo <url>") {
		t.Errorf("no --server: %v, want the command to type", err)
	}
}

// TestFollowRmAsksFirst: the app stops following after a question.
func TestFollowRmAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, `{"app":"shop","image":"ghcr.io/you/shop:main"}`)
	err := follow(context.Background(), []string{"rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || readFile(t, runs) != "" {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	var out bytes.Buffer
	if err := follow(context.Background(), []string{"rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here follow rm shop") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "shop no longer follows ghcr.io/you/shop:main") {
		t.Errorf("out = %q", out.String())
	}
}

// TestFollowShowsWhat: moin follow says what the app follows, and
// changes nothing.
func TestFollowShowsWhat(t *testing.T) {
	runs, _ := fakeServer(t, `{"app":"shop","repo":"git@github.com:you/shop.git","branch":"main"}`)
	var out bytes.Buffer
	if err := follow(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "the branch main of git@github.com:you/shop.git") {
		t.Errorf("out = %q", out.String())
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here follow show shop") || strings.Contains(ran, "set") || strings.Contains(ran, " rm") {
		t.Errorf("ssh ran %q", ran)
	}
	out.Reset()
	if err := follow(context.Background(), []string{"--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), `"branch": "main"`) || strings.Contains(out.String(), "public_key") {
		t.Errorf("err = %v, out %s", err, out.String())
	}
	fakeServer(t, `{"app":"shop"}`)
	out.Reset()
	if err := follow(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "Follows nothing") {
		t.Errorf("err = %v, out %q", err, out.String())
	}
}

// TestFollowOldFormsAreGone: --off and the flags of follow set on the
// list stop with the new form and reach no server.
func TestFollowOldFormsAreGone(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for args, want := range map[string]string{
		"--app shop --server prod --off":                              "follow rm --app <app> --server <server>",
		"--app shop --server prod --branch main":                      "follow set --repo <url> --branch <name> --app <app> --server <server>",
		"--app shop --server prod --repo git@github.com:you/shop.git": "follow set --repo <url> --branch <name> --app <app> --server <server>",
		"--app shop --server prod --image=ghcr.io/you/shop:main":      "follow set --image <ref> --app <app> --server <server>",
	} {
		err := follow(context.Background(), strings.Fields(args), strings.NewReader(""), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "you/shop") {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

// TestHereFollowNeedsItsVerb: the old `here follow <app>`, which set the
// follow from stdin, is a usage error now, never a read.
func TestHereFollowNeedsItsVerb(t *testing.T) {
	for _, args := range [][]string{{"shop"}, {"off", "shop"}} {
		err := hereFollow(context.Background(), args, strings.NewReader(`{"image":"ghcr.io/you/shop:main"}`), &bytes.Buffer{})
		if !errors.As(err, new(usageError)) {
			t.Errorf("here follow %q: %v, want a usage error", args, err)
		}
	}
}

// TestRepoNeverShowsAToken: follow set takes a repo address only
// without a password or a token, and stops on any other without saying
// it. A clean HTTPS address becomes its SSH address. One saved before
// with a secret shows hidden.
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
		err := follow(context.Background(), []string{"set", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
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
		if err := follow(context.Background(), []string{"set", "--repo", repo, "--branch", "main", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
			t.Errorf("%q: %v", repo, err)
		}
		if got := readFile(t, stdin); !strings.Contains(got, `"repo":"`+want+`"`) {
			t.Errorf("%q: the server read %s, want %s", repo, got, want)
		}
	}
	fakeServer(t, `{"app":"shop","repo":"https://ada:`+secret+`@github.com/you/shop.git","branch":"main"}`)
	var out bytes.Buffer
	if err := follow(context.Background(), []string{"--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || strings.Contains(out.String(), secret) || !strings.Contains(out.String(), "<hidden: it held a password or token>") {
		t.Errorf("the list: %v, %s", err, out.String())
	}
}
