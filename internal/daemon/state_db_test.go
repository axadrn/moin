package daemon

import (
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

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
