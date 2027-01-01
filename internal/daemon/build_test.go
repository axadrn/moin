package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func TestNeededVariablesNamesOnlyThoseWithoutADefault(t *testing.T) {
	for text, want := range map[string][]string{
		"plain":                          {},
		"${A}":                           {"A"},
		"$A/$B_2":                        {"A", "B_2"},
		"postgres://u:${PASS}@db/${DB}":  {"PASS", "DB"},
		"${A:-x} ${B-} ${C:?no} ${D:+y}": {},
		"${A:-${B}} ${C}":                {"C"},
		"$$A $${B} costs 5$":             {},
		"${A":                            {},
		"$$$A":                           {"A"},
	} {
		if got := neededVariables(text); !slices.Equal(got, want) {
			t.Errorf("neededVariables(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestServerEnvFilesPutsTheServerValuesAfterTheCommittedFile(t *testing.T) {
	src := t.TempDir()
	committed := filepath.Join(src, "api", ".env")
	if err := os.MkdirAll(filepath.Dir(committed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(committed, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []any{map[string]any{"path": committed, "required": true}, map[string]any{"path": filepath.Join(src, ".env")}, filepath.Join(src, "web.env")}
	body, err := json.Marshal(serverEnvFiles(src, files, "/server/app.env"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal([]any{files[0], "/server/app.env", "/server/app.env", files[2]})
	if string(body) != string(want) {
		t.Fatalf("env_file = %s, want %s", body, want)
	}
	if isDotEnv(src, filepath.Join(src, "..", ".env")) || isDotEnv(src, "/etc/.env") {
		t.Fatal("an .env outside the source counts as the server's")
	}
}

func TestCheckRailpackVersionsStopsOnlyForAnOpenLanguage(t *testing.T) {
	for name, tc := range map[string]struct {
		info string
		want string
	}{
		"open node":      {`{"node":{"resolvedVersion":"24.24.0","source":"railpack default"}}`, `{"packages":{"node":"24.24"}}`},
		"two open":       {`{"php":{"resolvedVersion":"8.4.29","source":"railpack default"},"node":{"resolvedVersion":"24.24.0","source":"railpack default"}}`, `{"packages":{"node":"24.24","php":"8.4"}}`},
		"pinned":         {`{"node":{"resolvedVersion":"24.24.0","source":"package.json > engines > node"}}`, ""},
		"static site":    {`{"caddy":{"resolvedVersion":"2.11.9","source":"railpack default"}}`, ""},
		"only the tools": {`{"java":{"resolvedVersion":"21.0.13","source":"custom config"},"maven":{"resolvedVersion":"3.10.3","source":"railpack default"}}`, ""},
	} {
		var info railpackInfoFile
		if err := json.Unmarshal([]byte(`{"resolvedPackages":`+tc.info+`}`), &info); err != nil {
			t.Fatal(err)
		}
		err := checkRailpackVersions(info)
		if tc.want == "" && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want %s", name, err, tc.want)
		}
	}
}

func TestWriteDeployEnvAddsTheCommitAndTag(t *testing.T) {
	dir := t.TempDir()
	committed, out := filepath.Join(dir, "committed"), filepath.Join(dir, ".env")
	if err := os.WriteFile(committed, []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{committed: "A=1\nMOIN_COMMIT=abc\n", filepath.Join(dir, "none"): "MOIN_COMMIT=abc\n"} {
		if err := writeDeployEnv(file, out, "abc", ""); err != nil {
			t.Fatal(err)
		}
		if body, _ := os.ReadFile(out); string(body) != want {
			t.Errorf(".env = %q, want %q", body, want)
		}
	}
	if err := writeDeployEnv(committed, out, "abc", "v1.2.0"); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(out); string(body) != "A=1\nMOIN_COMMIT=abc\nMOIN_TAG=v1.2.0\n" {
		t.Errorf(".env with tag = %q", body)
	}
}

func TestSaveEnvKeepsTheCommitName(t *testing.T) {
	a := newApps(t.TempDir())
	if _, err := a.saveEnv("shop", func(env map[string]string) { env[protocol.CommitVar] = "x" }); err == nil {
		t.Fatal("MOIN_COMMIT was set by hand")
	}
	if _, err := a.saveEnv("shop", func(env map[string]string) { env[protocol.TagVar] = "v1" }); err == nil {
		t.Fatal("MOIN_TAG was set by hand")
	}
}

func TestCheckBuildFileStaysInTheCommit(t *testing.T) {
	src := t.TempDir()
	if err := os.Symlink("/etc/hostname", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Dockerfile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(src, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, ok := range map[string]bool{"Dockerfile": true, "missing": false, "folder": false, "link": false, "../x": false} {
		if err := checkBuildFile(src, name); (err == nil) != ok {
			t.Errorf("checkBuildFile(%q) = %v", name, err)
		}
	}
}

func TestSetImageGivesEveryServiceItsOwnImage(t *testing.T) {
	d := &deployRun{start: protocol.DeployStart{App: "shop", Number: 3}, detected: protocol.Detected{Service: "web"}}
	web := map[string]any{"image": "ghcr.io/you/shop:abc"}
	worker := map[string]any{"image": "ghcr.io/you/shop:abc"}
	built := map[string]any{"build": map[string]any{"context": "."}}
	setImage(d, "web", web)
	setImage(d, "worker", worker)
	setImage(d, "jobs", built)
	if web["image"] != worker["image"] || built["image"] != "shop-jobs:3" {
		t.Fatalf("web %v, worker %v, jobs %v", web, worker, built)
	}
	d.running = map[string]string{"web": "shop:111111111111", "worker": "shop:222222222222"}
	setImage(d, "worker", worker)
	if worker["image"] != "shop:222222222222" {
		t.Fatalf("a restart gave worker %v", worker["image"])
	}
}
