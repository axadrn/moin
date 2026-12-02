package daemon

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

// TestMoveToStateDB: alerts.json, backups.json, knocks.db and restores/
// move into state.db and go. state.db wins, and twice changes nothing.
func TestMoveToStateDB(t *testing.T) {
	dir := t.TempDir()
	writeOldStateFiles(t, dir)

	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if hasAny(dir, oldStateFiles) {
		t.Fatal("old files are left")
	}
	checkMovedState(t, dir)

	// Twice changes nothing.
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	checkMovedState(t, dir)

	// state.db wins over an old file that is left.
	writeOldState(t, filepath.Join(dir, "alerts.json"), `{"open":{"disk":{"title":"old"}},"missed":9}`)
	writeOldState(t, filepath.Join(dir, "backups.json"), `{"/data/app.db":{"copy_error":"old"}}`)
	writeOldState(t, filepath.Join(dir, "restores", "r1.json"), `{"id":"r1","app":"shop","state":"done"}`)
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if hasAny(dir, oldStateFiles) {
		t.Fatal("old files are left")
	}
	checkMovedState(t, dir)
}

// writeOldStateFiles writes the files an older daemon kept: an open
// alert, the state of one database, two knocks and two restores, one of
// them cut off.
func writeOldStateFiles(t *testing.T, dir string) {
	t.Helper()
	writeOldState(t, filepath.Join(dir, "alerts.json"), `{"open":{"crash/shop":{"event":"crash","server":"prod","app":"shop","title":"shop keeps crashing"}},"restarts":{"shop":[0,1,2,3]},"missed":2}`)
	writeOldState(t, filepath.Join(dir, "backups.json"), `{"/data/app.db":{"last_copy":"2026-11-30T10:00:00Z","checked_at":"2026-11-30T11:00:00Z","checked_copy":"20261130T100000Z-000001","bucket_down":true}}`)
	writeOldState(t, filepath.Join(dir, "restores", "r1.json"), `{"id":"r1","app":"shop","database":"/data/app.db","undo":"20261130T120000Z-000001","state":"running"}`)
	finished := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	writeOldState(t, filepath.Join(dir, "restores", "r2.json"), `{"id":"r2","app":"shop","database":"/data/app.db","undo":"20261130T090000Z-000001","state":"done","finished_at":"`+finished+`"}`)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "knocks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	minute := time.Now().Unix() / 60
	_, err = old.Exec(`CREATE TABLE knocks (minute INTEGER, name TEXT, count INTEGER, PRIMARY KEY (minute, name));
INSERT INTO knocks VALUES (?, 'ssh', 3), (?, 'postgres', 4)`, minute, minute)
	if err != nil {
		t.Fatal(err)
	}
}

// checkMovedState checks that state.db says what writeOldStateFiles
// wrote.
func checkMovedState(t *testing.T, dir string) {
	t.Helper()
	w := newWatch(newApps(dir))
	if w.open["crash/shop"].Title != "shop keeps crashing" || len(w.open) != 1 || len(w.restarts["shop"]) != 4 || w.missed != 2 {
		t.Errorf("watch = %+v, %v, %d", w.open, w.restarts, w.missed)
	}
	b := newApps(dir).backups
	s := b.states["/data/app.db"]
	if s == nil || !s.LastCopy.Equal(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)) || !s.BucketDown || s.CheckedCopy != "20261130T100000Z-000001" || s.CopyError != "" || !s.FailingSince.IsZero() {
		t.Errorf("backups = %+v", s)
	}
	knocks, err := KnocksHere(dir)
	if err != nil || knocks.All.Total != 7 {
		t.Errorf("knocks = %+v, %v", knocks.All, err)
	}
	marks := map[string]restoreMark{}
	for _, mark := range b.marks() {
		marks[mark.ID] = mark
	}
	if len(marks) != 2 || marks["r1"].State != protocol.RestoreRunning || marks["r1"].FinishedAt != nil || marks["r2"].FinishedAt == nil || !b.restoring("shop") {
		t.Errorf("restores = %+v", marks)
	}
}

func writeOldState(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An old file the move cannot read is left out, with a line in the log,
// and goes. The others move.
func TestMoveToStateDBWithBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	log := journal(t)
	writeOldStateFiles(t, dir)
	writeOldState(t, filepath.Join(dir, "restores", "r3.json"), "broken")
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	checkMovedState(t, dir)
	for _, name := range []string{"alerts.json", "backups.json", "knocks.db"} {
		writeOldState(t, filepath.Join(dir, name), "broken")
	}
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if hasAny(dir, oldStateFiles) {
		t.Fatal("old files are left")
	}
	checkMovedState(t, dir)
	for _, name := range []string{"restores/r3.json", "alerts.json", "backups.json", "knocks.db"} {
		if !strings.Contains(log.String(), name+" is left out") {
			t.Errorf("no line in the log for %s: %s", name, log.String())
		}
	}
}

// The daemon that starts and a command over SSH move at once: the old
// files move once, and nothing is lost or doubled.
func TestMoveToStateDBTwiceAtOnce(t *testing.T) {
	dir := t.TempDir()
	writeOldStateFiles(t, dir)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() { errs <- MoveToAppJSON(dir) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if hasAny(dir, oldStateFiles) {
		t.Fatal("old files are left")
	}
	checkMovedState(t, dir)
}

// A restore is written down before it starts. A daemon that starts after
// the command died finds it running.
func TestRestoreFoundAfterACrash(t *testing.T) {
	if dir := os.Getenv("MOIN_TEST_CRASH_DIR"); dir != "" {
		b := newApps(dir).backups
		if err := b.writeRestore(restoreMark{ID: "r1", App: "shop", Database: "/data/app.db", State: protocol.RestoreRunning}); err != nil {
			os.Exit(1)
		}
		// Gone, without a word, like a command whose SSH connection broke.
		os.Exit(3)
	}
	dir := t.TempDir()
	command := exec.Command(os.Args[0], "-test.run=^TestRestoreFoundAfterACrash$")
	command.Env = append(os.Environ(), "MOIN_TEST_CRASH_DIR="+dir)
	if err := command.Run(); err == nil || command.ProcessState.ExitCode() != 3 {
		t.Fatalf("the command did not die where it should: %v", err)
	}
	b := newApps(dir).backups
	marks := b.marks()
	if len(marks) != 1 || marks[0].ID != "r1" || marks[0].State != protocol.RestoreRunning || !b.restoring("shop") {
		t.Fatalf("after the crash: %+v", marks)
	}
}

// The daemon and the commands over SSH write state.db at once: each waits
// for the others, and nothing is lost.
func TestStateDBWritersAtOnce(t *testing.T) {
	dir := t.TempDir()
	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, 5*writers)
	for i := range writers {
		wg.Go(func() {
			b := newApps(dir).backups
			mark := restoreMark{ID: fmt.Sprintf("r%d", i), App: "shop", State: protocol.RestoreRunning}
			errs <- b.writeRestore(mark)
			mark.State = protocol.RestoreDone
			errs <- b.writeRestore(mark)
			errs <- saveKnocks(dir, time.Now(), map[string]int64{"ssh": 1})
		})
		wg.Go(func() {
			errs <- writeStates(dir, map[string]*state{fmt.Sprintf("/data/%d.db", i): {CheckedCopy: "c"}})
			errs <- changeState(dir, func(tx *sql.Tx) error { return insertWatch(tx, watchState{Missed: i}) })
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	marks := newApps(dir).backups.marks()
	done := 0
	for _, mark := range marks {
		if mark.State == protocol.RestoreDone {
			done++
		}
	}
	knocks, err := KnocksHere(dir)
	if len(marks) != writers || done != writers || err != nil || knocks.All.Total != writers {
		t.Fatalf("restores %d, done %d, knocks %d, %v", len(marks), done, knocks.All.Total, err)
	}
	if states := newApps(dir).backups.states; len(states) != 1 {
		t.Fatalf("backups = %v, want the last whole write", states)
	}
}
