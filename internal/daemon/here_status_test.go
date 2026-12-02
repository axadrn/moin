package daemon

import (
	"slices"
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
	if len(needs) != 1 || needs[0].Text != "shop: no backup yet." || needs[0].Command != "moin backups set --bucket <name> --server prod" {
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

// A name from before the strict rule works on, with one line that says
// how to rename it. A name that fits has none.
func TestStatusSaysRenameOnce(t *testing.T) {
	want := Need{Text: "Web_1: rename it once.", Command: "moin servers rename <new-name> --server Web_1"}
	useConfig(t, "name: Web_1\n")
	if needs := StatusHere(t.Context(), t.TempDir()).Needs; !slices.Contains(needs, want) {
		t.Errorf("needs %+v, want %+v", needs, want)
	}
	useConfig(t, "name: web-1\n")
	for _, need := range StatusHere(t.Context(), t.TempDir()).Needs {
		if strings.Contains(need.Command, "servers rename") {
			t.Errorf("web-1 fits, and got %+v", need)
		}
	}
}
