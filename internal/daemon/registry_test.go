package daemon

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The logins are read from Docker's own config.json: the host, the user,
// and docker.io for Docker Hub. The token is never answered.
func TestRegistriesHere(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	list, err := RegistriesHere()
	if err != nil || len(list) != 0 {
		t.Fatalf("without a config.json: %v, %v", list, err)
	}
	auth := func(login string) string { return base64.StdEncoding.EncodeToString([]byte(login)) }
	config := `{"auths": {"ghcr.io": {"auth": "` + auth("ada:a-token") + `"}, "https://index.docker.io/v1/": {"auth": "` + auth("bob:hub-token") + `"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err = RegistriesHere()
	want := []Registry{{Registry: "docker.io", User: "bob"}, {Registry: "ghcr.io", User: "ada"}}
	if err != nil || len(list) != 2 || list[0] != want[0] || list[1] != want[1] {
		t.Fatalf("got %+v, %v, want %+v", list, err, want)
	}
}

// A registry is a host, never an option of docker or a path.
func TestSetRegistryRefusesWhatIsNoRegistry(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	for _, registry := range []string{"", "--config=/tmp", "ghcr.io/ada", "ghcr.io x"} {
		err := SetRegistryHere(t.Context(), Registry{Registry: registry, User: "ada", Token: "secret"})
		if err == nil || !strings.Contains(err.Error(), "is not a registry") {
			t.Errorf("%q: %v", registry, err)
		}
	}
	if err := SetRegistryHere(t.Context(), Registry{Registry: "ghcr.io", User: "ada"}); err == nil {
		t.Error("a login without a token was taken")
	}
	if err := RemoveRegistryHere(t.Context(), "ghcr.io"); err == nil || !strings.Contains(err.Error(), "no login for ghcr.io") {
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

// A new image under the tag deploys once, the same image again does
// nothing, and a deploy that fails alerts with the image's short ID.
func TestFollowDeploysEachNewImageOnce(t *testing.T) {
	first, second := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	fake := &fakeFollower{head: first}
	fw := fake.follower()
	f := fw.look(t.Context(), Follow{App: "shop", Image: "ghcr.io/ada/shop:main"})
	f = fw.look(t.Context(), f)
	if f.ImageID != first || f.Commit != "" || len(fake.deployed) != 1 || len(fake.alerts) != 0 {
		t.Fatalf("after two looks at one image: %+v, deployed %q, alerts %v", f, fake.deployed, fake.alerts)
	}
	fake.head, fake.fail = second, errors.New("the app did not start")
	f = fw.look(t.Context(), f)
	f = fw.look(t.Context(), f)
	if f.ImageID != second || len(fake.deployed) != 2 || len(fake.alerts) != 1 || fake.alerts[0].Title != "shop: the deploy of bbbbbbbbbbbb from ghcr.io/ada/shop:main failed" {
		t.Fatalf("a new image that fails: %+v, deployed %q, alerts %+v", f, fake.deployed, fake.alerts)
	}
}

// An image moin cannot pull alerts once while it lasts.
func TestFollowAlertsAnImageItCannotPullOnce(t *testing.T) {
	fake := &fakeFollower{readFail: errors.New("unauthorized")}
	fw := fake.follower()
	f := Follow{App: "shop", Image: "ghcr.io/ada/shop:main"}
	for range 3 {
		f = fw.look(t.Context(), f)
	}
	alerts := fake.alerts
	if len(fake.deployed) != 0 || len(alerts) != 1 || !strings.HasSuffix(alerts[0].Title, "cannot read the image ghcr.io/ada/shop:main") {
		t.Fatalf("deployed %q, alerts %+v", fake.deployed, alerts)
	}
}

// Following an image replaces the branch the app followed: its deploy
// key goes. Following a branch again forgets the image.
func TestFollowImageReplacesTheBranch(t *testing.T) {
	if _, err := os.Stat("/usr/bin/ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	dir := t.TempDir()
	a := newApps(dir)
	if err := os.MkdirAll(a.appDir("shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	f, err := FollowHere(dir, "shop", "git@example.com:ada/shop.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	// The public half is read from the key, and not kept.
	info, err := os.Stat(a.deployKey("shop"))
	if err != nil || info.Mode().Perm() != 0o600 || !strings.HasPrefix(f.PublicKey, "ssh-ed25519 ") || exists(a.deployKey("shop")+".pub") {
		t.Fatalf("the deploy key: %v %v, public %q", info, err, f.PublicKey)
	}
	if got, _ := a.following("shop"); got.Branch != "main" || got.PublicKey != "" {
		t.Fatalf("app.json follows %+v", got)
	}
	f, err = FollowImageHere(dir, "shop", "ghcr.io/ada/shop:main")
	if err != nil || f.Image != "ghcr.io/ada/shop:main" || f.Branch != "" || exists(a.deployKey("shop")) {
		t.Fatalf("follow the image: %+v, %v", f, err)
	}
	if _, err := FollowImageHere(dir, "shop", "--all-tags"); err == nil {
		t.Fatal("an option was taken as an image")
	}
	f, err = FollowHere(dir, "shop", "git@example.com:ada/shop.git", "main")
	if err != nil || f.Image != "" || f.Branch != "main" {
		t.Fatalf("follow the branch again: %+v, %v", f, err)
	}
	if f, err := FollowingHere(dir, "shop"); err != nil || f.Branch != "main" || f.Repo != "git@example.com:ada/shop.git" {
		t.Fatalf("what it follows: %+v, %v", f, err)
	}

	// `moin follow --off`: the follow and the deploy key go, the rest of
	// app.json stays.
	os.WriteFile(a.knownHosts("shop"), []byte("example.com ssh-ed25519 AAAA\n"), 0o600)
	f, err = UnfollowHere(dir, "shop")
	if err != nil || f.Branch != "main" || f.Repo != "git@example.com:ada/shop.git" {
		t.Fatalf("follow off: %+v, %v", f, err)
	}
	if _, ok := a.following("shop"); ok || exists(a.deployKey("shop")) || exists(a.knownHosts("shop")) || a.current("shop") != 1 {
		t.Fatal("after follow off the follow, the deploy key or its host key stayed, or current changed")
	}
	if _, err := UnfollowHere(dir, "shop"); err == nil || !strings.Contains(err.Error(), "follows nothing") {
		t.Fatalf("follow off twice: %v", err)
	}
	if f, err := FollowingHere(dir, "shop"); err != nil || f != (Follow{App: "shop"}) {
		t.Fatalf("after rm it follows nothing: %+v, %v", f, err)
	}
	if _, err := FollowingHere(dir, "blog"); !errors.Is(err, ErrNoApp) {
		t.Fatalf("no app: %v, want ErrNoApp", err)
	}
}

// An image reads as Docker reads it: the registry, the repository and the
// tag.
func TestSplitImage(t *testing.T) {
	for image, want := range map[string][3]string{
		"traefik/whoami":              {"docker.io", "traefik/whoami", "latest"},
		"nginx:1.27":                  {"docker.io", "library/nginx", "1.27"},
		"ghcr.io/ada/my-app:main":     {"ghcr.io", "ada/my-app", "main"},
		"localhost:5000/my-app":       {"localhost:5000", "my-app", "latest"},
		"ghcr.io/ada/my-app@sha256:1": {"", "", ""},
	} {
		registry, repository, tag := splitImage(image)
		if [3]string{registry, repository, tag} != want {
			t.Errorf("%s: %q %q %q, want %q", image, registry, repository, tag, want)
		}
	}
}

// The digest under a tag is asked with HEAD, which Docker Hub does not
// count as a pull, and the token comes from where the registry says,
// with the server's login.
func TestRemoteDigestAsksWithHead(t *testing.T) {
	var methods []string
	var registry *httptest.Server
	registry = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			if user, token, _ := r.BasicAuth(); user != "ada" || token != "a-token" || r.URL.Query().Get("scope") != "repository:ada/my-app:pull" {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"token": "t1"}`))
		case r.URL.Path == "/v2/ada/my-app/manifests/main":
			methods = append(methods, r.Method)
			if r.Header.Get("Authorization") != "Bearer t1" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="`+registry.URL+`/token",service="test",scope="repository:ada/my-app:pull"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
				w.WriteHeader(http.StatusNotAcceptable)
				return
			}
			w.Header().Set("Docker-Content-Digest", "sha256:3f2a")
		default:
			http.NotFound(w, r)
		}
	}))
	defer registry.Close()
	old := registryClient
	registryClient = registry.Client()
	t.Cleanup(func() { registryClient = old })
	host := strings.TrimPrefix(registry.URL, "https://")
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	config := `{"auths": {"` + host + `": {"auth": "` + base64.StdEncoding.EncodeToString([]byte("ada:a-token")) + `"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := remoteDigest(t.Context(), host+"/ada/my-app:main"); got != "sha256:3f2a" {
		t.Fatalf("digest = %q, %v", got, err)
	}
	if strings.Join(methods, " ") != "HEAD HEAD" {
		t.Errorf("asked with %q, want HEAD only", methods)
	}
}

// A login a credential helper keeps is asked the way Docker asks it, and
// a token is never fetched from an http:// realm.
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
