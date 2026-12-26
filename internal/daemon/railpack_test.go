package daemon

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRailpackPrepareArgs(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL":       "postgres://user:hunter2@db/app",
		"STRIPE_KEY":         "sk_live_secret",
		"RAILPACK_START_CMD": "node server.js",
		"bad name":           "x",
	}
	args := railpackPrepareArgs("/rel/src", "/rel", env)
	joined := strings.Join(args, " ")
	for _, secret := range []string{"hunter2", "sk_live_secret", "bad name"} {
		if strings.Contains(joined, secret) {
			t.Errorf("args hold %q: %v", secret, args)
		}
	}
	for _, want := range []string{"prepare /rel/src", "--plan-out /rel/railpack-plan.json", "--info-out /rel/railpack-info.json", "--env DATABASE_URL=set", "--env STRIPE_KEY=set", "--env RAILPACK_START_CMD=node server.js"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %v", want, args)
		}
	}
}

func TestRailpackSecrets(t *testing.T) {
	build := func(env map[string]string) (map[string]any, string) {
		config := map[string]any{}
		service := map[string]any{"build": map[string]any{"args": map[string]any{"cache-key": "shop"}}}
		railpackSecrets(config, service, env)
		config["services"] = map[string]any{"web": service}
		body, _ := json.Marshal(config)
		args := service["build"].(map[string]any)["args"].(map[string]any)
		hash, _ := args["secrets-hash"].(string)
		return config, string(body) + "|" + hash
	}
	_, one := build(map[string]string{"API_KEY": "first-value", "MODE": "a"})
	if strings.Contains(one, "first-value") {
		t.Fatalf("compose holds a value: %s", one)
	}
	for _, want := range []string{`"API_KEY":{"environment":"API_KEY"}`, `"secrets":["API_KEY","MODE"]`, `"cache-key":"shop"`} {
		if !strings.Contains(one, want) {
			t.Errorf("compose lacks %s: %s", want, one)
		}
	}
	_, two := build(map[string]string{"API_KEY": "second-value", "MODE": "a"})
	if strings.Split(one, "|")[1] == strings.Split(two, "|")[1] {
		t.Error("secrets-hash must change with a value")
	}
	config := map[string]any{}
	service := map[string]any{"image": "shop-web:2"}
	railpackSecrets(config, service, map[string]string{"A": "b"})
	if len(config) != 0 || service["build"] != nil {
		t.Errorf("a service not built gets no secrets: %v %v", config, service)
	}
}

func TestSetEnv(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	_, err := a.saveEnv("shop", func(env map[string]string) {
		maps.Copy(env, map[string]string{"B": "it's \"q\" \\ $HOME ${X}\nline\r", "A": "1", "OLD": "gone"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.saveEnv("shop", func(env map[string]string) { delete(env, "OLD") }); err != nil {
		t.Fatal(err)
	}
	keys, err := EnvNamesOnServer(dir, "shop")
	if err != nil || !slices.Equal(keys, []string{"A", "B"}) {
		t.Fatalf("keys = %+v, %v", keys, err)
	}
	body, _ := os.ReadFile(a.envFile("shop"))
	want := "A=\"1\"\nB=\"it's \\\"q\\\" \\\\ \\$HOME \\${X}\\nline\\r\"\n"
	if string(body) != want {
		t.Fatalf("app.env = %q, want %q", body, want)
	}
	if info, _ := os.Stat(a.envFile("shop")); info.Mode().Perm() != 0o600 {
		t.Fatalf("app.env is %v", info.Mode())
	}
	if _, err := a.saveEnv("shop", func(env map[string]string) { env["x y"] = "3" }); err == nil {
		t.Fatal("a key a shell does not take was set")
	}
	if _, err := a.saveEnv("../etc", func(env map[string]string) { env["A"] = "1" }); err == nil {
		t.Fatal("an app name outside the apps was taken")
	}
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, ".env"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if args := a.envArgs("shop", src); len(args) != 4 || args[1] != filepath.Join(src, ".env") || args[3] != a.envFile("shop") {
		t.Fatalf("the source's .env goes first: %v", args)
	}
}
