package daemon

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/protocol"
)

func TestCleanFollowPath(t *testing.T) {
	valid := map[string]string{
		"":              "",
		".":             "",
		"./":            "",
		"./.":           "",
		"apps/web":      "apps/web",
		"apps/web/":     "apps/web",
		"./apps/web":    "apps/web",
		"./apps/web/":   "apps/web",
		"apps//web":     "apps/web",
		"apps/./web":    "apps/web",
		"services/v1.2": "services/v1.2",
	}
	for raw, want := range valid {
		got, err := CleanFollowPath(raw)
		if err != nil || got != want {
			t.Errorf("CleanFollowPath(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}

	invalid := []string{
		"/",
		"/apps/web",
		"-apps",
		"./-apps",
		"..",
		"../apps",
		"apps/../web",
		"apps/..",
		"apps\\web",
		"apps:web",
		"apps web",
		" apps/web",
		"apps/web ",
		"apps/\tweb",
		"apps/\nweb",
		"apps/\x00web",
		"apps/\x1bweb",
	}
	for _, raw := range invalid {
		got, err := CleanFollowPath(raw)
		if err == nil {
			t.Errorf("CleanFollowPath(%q) = %q, nil; want error", raw, got)
		}
	}
}

func TestFollowMonorepoSubfolder(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	writeRepoFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runGit("init", "-q", "-b", "main")
	writeRepoFile("README.md", "monorepo\n")
	writeRepoFile("apps/web/index.txt", "web v1\n")
	writeRepoFile("apps/api/main.txt", "api v1\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")

	dir := t.TempDir()
	a := newApps(dir)
	f := Follow{App: "web", Repo: "file://" + repo, Branch: "main", Path: "apps/web"}
	if err := writeState(a.appFile("web"), App{Current: 1, Follow: &f}); err != nil {
		t.Fatal(err)
	}

	type capture struct {
		start  protocol.DeployStart
		record DeployRecord
		files  map[string]string
	}
	var deployed []capture

	fw := newFollower(a, newBackups(a))
	fw.gitProtocol = "file"
	fw.runDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		files := readArchiveFiles(t, start.SourceFile)
		deployed = append(deployed, capture{
			start:  start,
			record: a.newRecord(start),
			files:  files,
		})
		return Result{Deploy: 2}, nil
	}

	fw.round(t.Context())
	if len(deployed) != 1 {
		t.Fatalf("deploys after initial commit = %d, want 1", len(deployed))
	}
	state, err := a.load("web")
	if err != nil || state.Follow == nil {
		t.Fatalf("load state: %v %+v", err, state)
	}
	commit1 := state.Follow.Commit
	tree1 := state.Follow.Tree
	if commit1 == "" || tree1 == "" {
		t.Fatalf("follow state missing commit or tree: %+v", state.Follow)
	}
	if deployed[0].start.Folder != "apps/web" {
		t.Errorf("start.Folder = %q, want apps/web", deployed[0].start.Folder)
	}
	if deployed[0].start.Commit != commit1 || deployed[0].record.Commit != commit1 {
		t.Errorf("commit lost: start=%q record=%q want=%q", deployed[0].start.Commit, deployed[0].record.Commit, commit1)
	}
	if got := mapKeys(deployed[0].files); !slices.Equal(got, []string{"index.txt"}) {
		t.Errorf("archived files = %v, want [index.txt]", got)
	}
	if deployed[0].files["index.txt"] != "web v1\n" {
		t.Errorf("archived content = %q", deployed[0].files["index.txt"])
	}

	writeRepoFile("apps/api/main.txt", "api v2\n")
	writeRepoFile("README.md", "updated\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "touch api only")

	fw.round(t.Context())
	if len(deployed) != 1 {
		t.Fatalf("unchanged subfolder should skip deploy, got %d deploys", len(deployed))
	}
	state, _ = a.load("web")
	if state.Follow.Commit == commit1 || state.Follow.Commit == "" {
		t.Fatalf("follow commit did not advance on skipped commit: %+v", state.Follow)
	}
	if state.Follow.Tree != tree1 {
		t.Fatalf("follow tree changed on skipped commit: got %q want %q", state.Follow.Tree, tree1)
	}
	commit2 := state.Follow.Commit

	writeRepoFile("apps/web/index.txt", "web v2\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "update web")

	fw.round(t.Context())
	if len(deployed) != 2 {
		t.Fatalf("changed subfolder should deploy, got %d deploys", len(deployed))
	}
	state, _ = a.load("web")
	commit3 := state.Follow.Commit
	tree2 := state.Follow.Tree
	if commit3 == commit2 || tree2 == tree1 || tree2 == "" {
		t.Fatalf("follow state not updated after changed subfolder: %+v", state.Follow)
	}
	if deployed[1].start.Folder != "apps/web" || deployed[1].record.Commit != commit3 {
		t.Errorf("second deploy metadata: folder=%q commit=%q want %q", deployed[1].start.Folder, deployed[1].record.Commit, commit3)
	}
	if got := mapKeys(deployed[1].files); !slices.Equal(got, []string{"index.txt"}) || deployed[1].files["index.txt"] != "web v2\n" {
		t.Errorf("second deploy archive = %v", deployed[1].files)
	}

	missing := fw.look(t.Context(), Follow{App: "web", Repo: "file://" + repo, Branch: "main", Path: "apps/missing"})
	if missing.Problem == "" {
		t.Errorf("missing subfolder should record a problem")
	}
	notDir := fw.look(t.Context(), Follow{App: "web", Repo: "file://" + repo, Branch: "main", Path: "README.md"})
	if notDir.Problem == "" {
		t.Errorf("file path instead of folder should record a problem")
	}
}

func TestFollowMonorepoSubfolderFailureAndRevert(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	writeRepoFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runGit("init", "-q", "-b", "main")
	writeRepoFile("apps/web/index.txt", "web v1\n")
	writeRepoFile("apps/api/main.txt", "api v1\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")

	dir := t.TempDir()
	a := newApps(dir)
	f := Follow{App: "web", Repo: "file://" + repo, Branch: "main", Path: "apps/web"}
	if err := writeState(a.appFile("web"), App{Current: 1, Follow: &f}); err != nil {
		t.Fatal(err)
	}

	var deploys int
	var alerts []alert.Message
	fw := newFollower(a, newBackups(a))
	fw.gitProtocol = "file"
	fw.alert = func(_ context.Context, m alert.Message) { alerts = append(alerts, m) }
	fw.runDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		deploys++
		files := readArchiveFiles(t, start.SourceFile)
		if files["index.txt"] == "broken\n" {
			return Result{Deploy: deploys}, errors.New("build failed")
		}
		return Result{Deploy: deploys}, nil
	}

	fw.round(t.Context())
	if deploys != 1 || len(alerts) != 0 {
		t.Fatalf("initial round: deploys=%d alerts=%d", deploys, len(alerts))
	}
	state, _ := a.load("web")
	tree1 := state.Follow.Tree

	writeRepoFile("apps/web/index.txt", "broken\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "break web")

	fw.round(t.Context())
	if deploys != 2 || len(alerts) != 1 || alerts[0].OK {
		t.Fatalf("broken round: deploys=%d alerts=%+v", deploys, alerts)
	}
	state, _ = a.load("web")
	brokenTree := state.Follow.Tree
	if brokenTree == "" || brokenTree == tree1 || state.Follow.Problem == "" {
		t.Fatalf("broken round did not record failed tree and problem: %+v", state.Follow)
	}

	writeRepoFile("apps/api/main.txt", "api v2\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "unrelated api change")

	fw.round(t.Context())
	if deploys != 2 || len(alerts) != 1 {
		t.Fatalf("unrelated commit retried or alerted: deploys=%d alerts=%+v", deploys, alerts)
	}
	state, _ = a.load("web")
	if state.Follow.Tree != brokenTree || state.Follow.Problem == "" {
		t.Fatalf("unrelated commit altered tree or cleared problem: %+v", state.Follow)
	}

	writeRepoFile("apps/web/index.txt", "web v1\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "revert web")

	fw.round(t.Context())
	if deploys != 3 || len(alerts) != 2 || !alerts[1].OK {
		t.Fatalf("revert round did not redeploy and recover: deploys=%d alerts=%+v", deploys, alerts)
	}
	state, _ = a.load("web")
	if state.Follow.Tree != tree1 || state.Follow.Problem != "" {
		t.Fatalf("revert round state = %+v, want tree=%s problem=empty", state.Follow, tree1)
	}
	goodCommit := state.Follow.Commit

	writeRepoFile("apps/web/index.txt", "web v2\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "cancelled update")

	ctx, cancel := context.WithCancel(t.Context())
	fw.runDeploy = func(ctx context.Context, _ protocol.DeployStart) (Result, error) {
		cancel()
		return Result{}, ctx.Err()
	}
	fw.round(ctx)
	state, _ = a.load("web")
	if state.Follow.Commit != goodCommit || state.Follow.Tree != tree1 || state.Follow.Problem != "" || len(alerts) != 2 {
		t.Fatalf("cancelled deploy updated state or alerted: state=%+v alerts=%+v", state.Follow, alerts)
	}
}

func readArchiveFiles(t *testing.T, archivePath string) map[string]string {
	t.Helper()
	file, err := os.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[hdr.Name] = string(body)
	}
}

func mapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
