package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
)

// TestMoveToAppJSON: the old small files of an app become its app.json,
// and are gone after.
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
	}
	if got, err := a.load("shop"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("shop = %+v %v, want %+v", got, err, want)
	}
	// An app with only some of the files.
	if got, _ := a.load("blog"); !reflect.DeepEqual(got, App{Current: 2}) {
		t.Errorf("blog = %+v", got)
	}
	for _, app := range []string{"shop", "blog"} {
		if a.hasOldFiles(app) {
			t.Errorf("%s still has old files", app)
		}
	}

	// Twice changes nothing.
	before, _ := os.ReadFile(a.appFile("shop"))
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(a.appFile("shop")); string(after) != string(before) {
		t.Errorf("the second move changed app.json: %s", after)
	}

	// Leftovers, like from a move that stopped halfway: app.json wins.
	writeOld(t, a, "shop", map[string]string{"current": "3", "images": "nginx:1\n"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.load("shop"); !reflect.DeepEqual(got, want) {
		t.Errorf("after leftovers: %+v", got)
	}
	if a.hasOldFiles("shop") {
		t.Error("the leftovers are still there")
	}

	// A deploy of an older moin that ended after the move: its current,
	// stopped and project win, the rest of app.json stays.
	writeOld(t, a, "shop", map[string]string{"current": "8\n", "project": "shop-b"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	want.Current, want.Stopped, want.Project = 8, false, "shop-b"
	if got, _ := a.load("shop"); !reflect.DeepEqual(got, want) || a.hasOldFiles("shop") {
		t.Errorf("after a newer current: %+v", got)
	}

	// A file it cannot read stops the move, and nothing is deleted.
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

// TestChangeKeepsEveryChange: writers at once, each like its own command
// over SSH, hold the app's lock, so no change is lost.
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
