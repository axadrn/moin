package cli

import (
	"os"
	"strings"
	"testing"
)

func TestCommitLineWorksAfterARenamedComposeFile(t *testing.T) {
	dir := t.TempDir()
	git := initTestGitRepo(t, dir)
	t.Chdir(dir)
	if err := os.WriteFile("docker-compose.yml", []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "--no-verify", "-m", "add compose")
	git("mv", "docker-compose.yml", "compose.yml")
	files, unstaged, err := changedFiles(t.Context(), ".", []string{"compose.yml", "docker-compose.yml"})
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %v, %v, want both names", files, err)
	}
	if line := commitLine("update", files, unstaged); !strings.HasPrefix(line, "git add compose.yml && ") {
		t.Fatalf("line = %s, want only the file that is still there added", line)
	}
	git("commit", "-q", "--no-verify", "-m", "rename")
	if err := os.Remove("compose.yml"); err != nil {
		t.Fatal(err)
	}
	if _, unstaged, err := changedFiles(t.Context(), ".", []string{"compose.yml", "docker-compose.yml"}); err != nil || len(unstaged) != 1 {
		t.Fatalf("unstaged = %v, %v, want the deleted file", unstaged, err)
	}
}
