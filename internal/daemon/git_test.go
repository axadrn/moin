package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckGitHost(t *testing.T) {
	for _, host := range []string{"github.com", "gitlab.example.com", "git.example:8443"} {
		if err := CheckGitHost(host); err != nil {
			t.Errorf("CheckGitHost(%q) = %v", host, err)
		}
	}
	for _, host := range []string{"", "https://github.com", "git hub.com", "../github.com", "github.com/x"} {
		if err := CheckGitHost(host); err == nil {
			t.Errorf("CheckGitHost(%q) = nil, want error", host)
		}
	}
}

func TestGitHostsAreSavedOnTheServer(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := SetGitHostOnServer("GitHub.com", "ghp_readonly"); err != nil {
		t.Fatal(err)
	}
	hosts, err := GitHostsOnServer()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Host != "github.com" {
		t.Fatalf("hosts = %+v", hosts)
	}
	body, _ := os.ReadFile(config)
	if !strings.Contains(string(body), "ghp_readonly") {
		t.Fatalf("token not saved:\n%s", body)
	}
	if err := RemoveGitHostOnServer("github.com"); err != nil {
		t.Fatal(err)
	}
	hosts, _ = GitHostsOnServer()
	if len(hosts) != 0 {
		t.Fatalf("hosts after remove = %+v", hosts)
	}
	if err := RemoveGitHostOnServer("github.com"); err == nil {
		t.Fatal("removing an unknown host succeeded")
	}
}

func TestGitRepoNormalizationAndAuth(t *testing.T) {
	for input, want := range map[string]string{
		"git@github.com:you/shop.git":            "https://github.com/you/shop.git",
		"ssh://git@github.com/you/shop.git":      "https://github.com/you/shop.git",
		"https://github.com/you/shop.git":        "https://github.com/you/shop.git",
		"https://GitLab.com/you/shop":            "https://GitLab.com/you/shop",
		"ssh://git@github.com:2222/you/shop.git": "https://github.com/you/shop.git",
		"git@[2001:db8::1]:you/shop.git":         "https://[2001:db8::1]/you/shop.git",
	} {
		if got := HTTPSRepo(input); got != want {
			t.Errorf("HTTPSRepo(%q) = %q, want %q", input, got, want)
		}
	}
	if got := RepoHost("git@github.com:you/shop.git"); got != "github.com" {
		t.Errorf("RepoHost = %q", got)
	}
	if !SameRepo("git@github.com:you/shop.git", "https://GitHub.com/you/shop") {
		t.Error("the same repo in different forms did not match")
	}
	env := gitAuthEnv("https://github.com/you/shop", "secret")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader") || !strings.Contains(joined, "Authorization: Basic ") {
		t.Fatalf("auth env = %v", env)
	}
	if strings.Contains(joined, "secret") {
		t.Fatalf("raw token in env: %v", env)
	}
	if len(gitAuthEnv("https://github.com/you/shop", "")) != 0 {
		t.Fatal("empty token added auth")
	}
	if len(gitAuthEnv("http://github.com/you/shop", "secret")) != 0 {
		t.Fatal("plaintext http got the token")
	}
}
