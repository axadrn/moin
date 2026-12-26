package daemon

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistriesOnServer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	list, err := RegistriesOnServer()
	if err != nil || len(list) != 0 {
		t.Fatalf("without a config.json: %v, %v", list, err)
	}
	auth := func(login string) string { return base64.StdEncoding.EncodeToString([]byte(login)) }
	config := `{"auths": {"ghcr.io": {"auth": "` + auth("ada:a-token") + `"}, "https://index.docker.io/v1/": {"auth": "` + auth("bob:registry-token") + `"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err = RegistriesOnServer()
	want := []Registry{{Registry: "docker.io", User: "bob"}, {Registry: "ghcr.io", User: "ada"}}
	if err != nil || len(list) != 2 || list[0] != want[0] || list[1] != want[1] {
		t.Fatalf("got %+v, %v, want %+v", list, err, want)
	}
}

func TestSetRegistryRefusesWhatIsNoRegistry(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	for _, registry := range []string{"", "--config=/tmp", "ghcr.io/ada", "ghcr.io x"} {
		err := SetRegistryOnServer(t.Context(), Registry{Registry: registry, User: "ada", Token: "secret"})
		if err == nil || !strings.Contains(err.Error(), "is not a registry") {
			t.Errorf("%q: %v", registry, err)
		}
	}
	if err := SetRegistryOnServer(t.Context(), Registry{Registry: "ghcr.io", User: "ada"}); err == nil {
		t.Error("a login without a token was taken")
	}
	if err := RemoveRegistryOnServer(t.Context(), "ghcr.io"); err == nil || !strings.Contains(err.Error(), "no login for ghcr.io") {
		t.Errorf("removing a login that is not there: %v", err)
	}
}

func TestValidImage(t *testing.T) {
	for image, want := range map[string]bool{"shop:dev": true, "ghcr.io/ada/shop:1.4": true, "ghcr.io/ada/shop@sha256:3f2a": true, "": false, "--platform=x": false, "a b": false} {
		if validImage(image) != want {
			t.Errorf("validImage(%q) = %v", image, !want)
		}
	}
}

func TestLoginFromACredentialHelper(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"auths": {"ghcr.io": {}}, "credsStore": "fake"}`), 0o600)
	helper := "#!/bin/sh\nread server\n[ \"$server\" = ghcr.io ] && echo '{\"Username\": \"ada\", \"Secret\": \"a-token\"}'\n"
	os.WriteFile(filepath.Join(dir, "docker-credential-fake"), []byte(helper), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	login, err := loginFor(t.Context(), "ghcr.io")
	if err != nil || login.User != "ada" || login.Token != "a-token" {
		t.Fatalf("login = %+v, %v", login, err)
	}
	if got := authorize(t.Context(), `Bearer realm="http://ghcr.io/token",service="ghcr.io"`, login); got != "" {
		t.Errorf("asked an http realm: %q", got)
	}
}
