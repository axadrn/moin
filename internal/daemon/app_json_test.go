package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestMoveToAppJSON(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	old := map[string]string{
		"current":         "7\n",
		"deploying":       `{"id":"d1","number":8}`,
		"stopped":         "",
		"project":         "shop\n",
		"volumes.json":    `{"data":"moin-shop_data"}`,
		"images":          "moin-shop-web:7\npostgres:16\n",
		"before-sql.json": `{"database":"/data/app.db","copy":"20261127T140700Z-482913"}`,
		"domains":         "shop.example.com\napi.example.com api\n",
		"htpasswd":        "ada:$2a$10$hash\n",
	}
	writeOld(t, a, "shop", old)
	writeOld(t, a, "blog", map[string]string{"current": "2"})

	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}

	want := App{
		Current:   7,
		Stopped:   true,
		Project:   "shop",
		Volumes:   map[string]string{"data": "moin-shop_data"},
		Images:    []string{"moin-shop-web:7", "postgres:16"},
		BeforeSQL: &sqlNote{Database: "/data/app.db", Copy: "20261127T140700Z-482913"},
		Domains:   []Domain{{Domain: "shop.example.com"}, {Domain: "api.example.com", Service: "api"}},
		Password:  &Password{User: "ada", Hash: "$2a$10$hash"},
	}
	if got, err := a.load("shop"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("shop = %+v %v, want %+v", got, err, want)
	}
	if got, _ := a.load("blog"); !reflect.DeepEqual(got, App{Current: 2}) {
		t.Errorf("blog = %+v", got)
	}
	for _, app := range []string{"shop", "blog"} {
		if a.hasOldFiles(app) {
			t.Errorf("%s still has old files", app)
		}
	}

	before, _ := os.ReadFile(a.appFile("shop"))
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(a.appFile("shop")); string(after) != string(before) {
		t.Errorf("the second move changed app.json: %s", after)
	}

	writeOld(t, a, "shop", map[string]string{"current": "3", "images": "nginx:1\n", "domains": "old.example.com\n", "htpasswd": "bob:$2a$10$old\n"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.load("shop"); !reflect.DeepEqual(got, want) {
		t.Errorf("after leftovers: %+v", got)
	}
	if a.hasOldFiles("shop") {
		t.Error("the leftovers are still there")
	}

	writeOld(t, a, "shop", map[string]string{"current": "8\n", "project": "shop-b"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	want.Current, want.Stopped, want.Project = 8, false, "shop-b"
	if got, _ := a.load("shop"); !reflect.DeepEqual(got, want) || a.hasOldFiles("shop") {
		t.Errorf("after a newer current: %+v", got)
	}

	writeOld(t, a, "blog", map[string]string{"domains": "blog.example.com\n", "htpasswd": "ada:$2a$10$hash\n"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	want = App{Current: 2, Domains: []Domain{{Domain: "blog.example.com"}}, Password: &Password{User: "ada", Hash: "$2a$10$hash"}}
	if got, _ := a.load("blog"); !reflect.DeepEqual(got, want) || a.hasOldFiles("blog") {
		t.Errorf("blog after its domains and password: %+v", got)
	}

	for _, body := range []string{"ada:$2a$10$hash\nbob:$2a$10$hash\n", "", " \n", "ada\n"} {
		writeOld(t, a, "docs", map[string]string{"htpasswd": body})
		err := MoveToAppJSON(dir)
		if err == nil || !strings.Contains(err.Error(), "Keep one user:hash line") {
			t.Errorf("htpasswd %q: %v", body, err)
		}
		if _, err := os.Stat(a.appFile("docs")); err == nil || !a.hasOldFiles("docs") {
			t.Errorf("htpasswd %q: a failed move wrote app.json or deleted the old files", body)
		}
		os.RemoveAll(a.appDir("docs"))
	}

	writeOld(t, a, "wiki", map[string]string{"project": "wiki"})
	if err := os.Mkdir(filepath.Join(a.appDir("wiki"), "current"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := MoveToAppJSON(dir); err == nil {
		t.Error("an unreadable current moved")
	}
	if _, err := os.Stat(a.appFile("wiki")); err == nil || !a.hasOldFiles("wiki") {
		t.Error("a failed move wrote app.json or deleted the old files")
	}
}

func TestMoveFollowIntoTheAppFolder(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	writeOld(t, a, "shop", map[string]string{"current": "7\n"})
	writeFollow(t, a, "shop", map[string]string{
		"follow.json":     `{"app":"shop","repo":"git@example.com:ada/shop.git","branch":"main","commit":"aaa1111","problem":"shop: the deploy of aaa1111 from main failed"}`,
		"key":             "private key",
		"key.pub":         "ssh-ed25519 AAAA moin shop",
		"known_hosts":     "example.com ssh-ed25519 AAAA\n",
		"deploy-1/src/go": "a clone a stopped deploy left",
	})
	writeFollow(t, a, "gone", map[string]string{"follow.json": `{"image":"ghcr.io/ada/gone:main"}`})

	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	want := App{Current: 7, Follow: &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main", Commit: "aaa1111", Problem: "shop: the deploy of aaa1111 from main failed"}}
	if got, err := a.load("shop"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("shop = %+v %v, want %+v", got, err, want)
	}
	if key, err := os.ReadFile(a.deployKey("shop")); string(key) != "private key" {
		t.Errorf("deploy.key = %q %v", key, err)
	}
	if info, err := os.Stat(a.deployKey("shop")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("deploy.key: %v %v", info, err)
	}
	if hosts, _ := os.ReadFile(a.knownHosts("shop")); string(hosts) != "example.com ssh-ed25519 AAAA\n" {
		t.Errorf("known_hosts = %q", hosts)
	}
	if exists(filepath.Join(dir, "follow")) || exists(a.deployKey("shop")+".pub") {
		t.Error("the follow folder or key.pub stayed")
	}

	before, _ := os.ReadFile(a.appFile("shop"))
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(a.appFile("shop")); string(after) != string(before) {
		t.Errorf("the second move changed app.json: %s", after)
	}

	writeFollow(t, a, "shop", map[string]string{"follow.json": `{"image":"ghcr.io/ada/shop:main"}`, "key": "an older key"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.load("shop"); !reflect.DeepEqual(got, want) {
		t.Errorf("after leftovers: %+v", got)
	}
	if key, _ := os.ReadFile(a.deployKey("shop")); string(key) != "private key" || exists(a.oldFollowDir("shop")) {
		t.Errorf("after leftovers the deploy key is %q, the follow folder %v", key, exists(a.oldFollowDir("shop")))
	}

	writeFollow(t, a, "blog", map[string]string{"follow.json": `{"image":"ghcr.io/ada/blog:main","image_id":"sha256:abc"}`})
	if err := writeState(a.appFile("blog"), App{Current: 2}); err != nil {
		t.Fatal(err)
	}
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.load("blog"); !reflect.DeepEqual(got, App{Current: 2, Follow: &Follow{Image: "ghcr.io/ada/blog:main", ImageID: "sha256:abc"}}) {
		t.Errorf("blog = %+v", got)
	}

	for _, body := range []string{"{", "[]"} {
		writeOld(t, a, "wiki", map[string]string{"current": "1"})
		writeFollow(t, a, "wiki", map[string]string{"follow.json": body, "key": "wiki key"})
		if err := MoveToAppJSON(dir); err == nil || !strings.Contains(err.Error(), "follow.json") {
			t.Errorf("follow.json %q: %v", body, err)
		}
		if exists(a.appFile("wiki")) || exists(a.deployKey("wiki")) || !exists(filepath.Join(a.oldFollowDir("wiki"), "key")) {
			t.Errorf("follow.json %q: a failed move wrote app.json or moved the key", body)
		}
		os.RemoveAll(a.appDir("wiki"))
		os.RemoveAll(a.oldFollowDir("wiki"))
	}
}

func writeFollow(t *testing.T, a *apps, app string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		name = filepath.Join(a.oldFollowDir(app), name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func writeOld(t *testing.T, a *apps, app string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(a.appDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(a.appDir(app), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChangeKeepsEveryChange(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			a := newApps(dir)
			defer a.lock("shop")()
			err := a.change("shop", func(state *App) error {
				state.Images = append(state.Images, fmt.Sprintf("image:%d", i))
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	state, err := newApps(dir).load("shop")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if !slices.Contains(state.Images, fmt.Sprintf("image:%d", i)) {
			t.Errorf("image:%d is lost: %v", i, state.Images)
		}
	}
}

func TestDomainsAddKeepsEvery(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := newApps(dir).addDomain("shop", Domain{Domain: fmt.Sprintf("shop-%d.example.com", i)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	a := newApps(dir)
	list := a.domainList("shop")
	for i := range 20 {
		if !slices.Contains(list, Domain{Domain: fmt.Sprintf("shop-%d.example.com", i)}) {
			t.Errorf("shop-%d.example.com is lost: %v", i, list)
		}
	}
	if err := a.addDomain("shop", Domain{Domain: "shop-1.example.com"}); err == nil {
		t.Error("the same domain twice")
	}
	if removed, err := a.removeDomain("shop", "shop-1.example.com"); err != nil || removed.Domain != "shop-1.example.com" || len(a.domainList("shop")) != 19 {
		t.Errorf("remove: %v %v", removed, err)
	}
}
