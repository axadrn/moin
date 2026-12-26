package daemon

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

func TestChangeKeepsEveryChange(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			a := newApps(dir)
			unlock, err := a.lockApp("shop")
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			err = a.change("shop", func(state *App) error {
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
