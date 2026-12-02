package daemon

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

// An app with a database and no bucket has no backup yet. With a bucket,
// a copy that did not restore is a need, with the last copy that did.
func TestBackupNeeds(t *testing.T) {
	shop := map[string][]protocol.DatabaseBackup{"shop": {{Database: "data/app.db"}}, "site": nil}
	needs := backupNeeds(Config{Name: "prod"}, shop)
	if len(needs) != 1 || needs[0].Text != "shop: no backup yet." || needs[0].Command != "moin bucket set prod" {
		t.Fatalf("no bucket: %+v", needs)
	}
	withBucket := Config{Name: "prod", Bucket: &Bucket{}}
	if needs := backupNeeds(withBucket, shop); len(needs) != 0 {
		t.Fatalf("a bucket and no failed check: %+v", needs)
	}
	proven := protocol.NewCopyID(time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC))
	failed := map[string][]protocol.DatabaseBackup{"shop": {{Database: "data/app.db", CheckError: "no such table: users", CheckedCopy: proven}}}
	needs = backupNeeds(withBucket, failed)
	if len(needs) != 1 || needs[0].Text != "shop: today's backup is not proven. Last proven copy: Nov 26 03:00 UTC." || needs[0].Command != "moin backups --app shop --server prod" {
		t.Fatalf("a failed check: %+v", needs)
	}
	failed["shop"][0].CheckedCopy = ""
	if needs := backupNeeds(withBucket, failed); len(needs) != 1 || !strings.HasSuffix(needs[0].Text, "Last proven copy: none yet.") {
		t.Fatalf("never proven: %+v", needs)
	}
}

// The status says the name the server was given, and none for a server
// without one: never its hostname, which the laptop would take as a name.
func TestStatusSaysTheName(t *testing.T) {
	useConfig(t, "name: web-1\n")
	if got := StatusHere(t.Context(), t.TempDir()).Name; got != "web-1" {
		t.Errorf("name = %q, want web-1", got)
	}
	useConfig(t, "")
	if got := StatusHere(t.Context(), t.TempDir()).Name; got != "" {
		t.Errorf("name = %q, want none", got)
	}
}

// The status says the commit the live release runs, the folder of the
// repo it came from, when it started, and the branch the app follows: a
// deploy from a folder checks them.
func TestStatusSaysTheLiveCommit(t *testing.T) {
	useConfig(t, "name: web-1\n")
	dir := t.TempDir()
	a := newApps(dir)
	at := time.Date(2026, 11, 30, 14, 2, 0, 0, time.UTC)
	commit := strings.Repeat("a1b2c3d4", 5)
	if err := writeState(filepath.Join(a.releaseDir("blog", 2), "deploy.json"), DeployRecord{Number: 2, At: at, Status: deployOK, Commit: commit, Folder: "apps/blog", Image: "ghcr.io/you/blog:main"}); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(filepath.Join(a.appDir("blog"), "current"), []byte("2\n")); err != nil {
		t.Fatal(err)
	}
	if err := saveFollow(dir, Follow{App: "blog", Repo: "git@github.com:you/blog.git", Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	apps := StatusHere(t.Context(), dir).Apps
	if len(apps) != 1 || apps[0].Commit != commit || apps[0].Folder != "apps/blog" || !apps[0].Deployed.Equal(at) || apps[0].Branch != "main" || apps[0].Image != "ghcr.io/you/blog:main" {
		t.Fatalf("apps = %+v", apps)
	}
}
