package counts

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/watcher"
)

func apps(releases map[string]int) []report.App {
	var out []report.App
	for name, release := range releases {
		out = append(out, report.App{Name: name, Release: release})
	}
	return out
}

func TestDeltas(t *testing.T) {
	knocks := func(total int64) *report.Knocks { return &report.Knocks{Total: total} }
	prev := func(r report.Report) *report.Report { return &r }
	cases := []struct {
		name            string
		before          *report.Report
		report          report.Report
		deploys, knocks int64
	}{
		{"first report counts nothing", nil, report.Report{Apps: apps(map[string]int{"shop": 7, "blog": 2}), Knocks: knocks(40)}, 0, 0},
		{"nothing new", prev(report.Report{Apps: apps(map[string]int{"shop": 7}), Knocks: knocks(40)}), report.Report{Apps: apps(map[string]int{"shop": 7}), Knocks: knocks(40)}, 0, 0},
		{"a jump counts each release", prev(report.Report{Apps: apps(map[string]int{"shop": 7}), Knocks: knocks(40)}), report.Report{Apps: apps(map[string]int{"shop": 10}), Knocks: knocks(45)}, 3, 5},
		{"a rollback is no deploy", prev(report.Report{Apps: apps(map[string]int{"shop": 7})}), report.Report{Apps: apps(map[string]int{"shop": 5})}, 0, 0},
		{"a new app counts once", prev(report.Report{Apps: apps(map[string]int{"shop": 7})}), report.Report{Apps: apps(map[string]int{"shop": 7, "blog": 4})}, 1, 0},
		{"a new app never deployed counts nothing", prev(report.Report{}), report.Report{Apps: apps(map[string]int{"shop": 0})}, 0, 0},
		{"a lower total is a reset", prev(report.Report{Knocks: knocks(900)}), report.Report{Knocks: knocks(12)}, 0, 12},
		{"no knocks in the report counts no knocks", prev(report.Report{Knocks: knocks(900)}), report.Report{}, 0, 0},
		{"a huge jump counts at most maxDeploys", prev(report.Report{Apps: apps(map[string]int{"shop": 7})}), report.Report{Apps: apps(map[string]int{"shop": 2_000_000_000})}, maxDeploys, 0},
		{"a negative release counts nothing", prev(report.Report{Apps: apps(map[string]int{"shop": 7})}), report.Report{Apps: apps(map[string]int{"shop": -5})}, 0, 0},
		{"huge knocks count at most maxKnocks", prev(report.Report{}), report.Report{Knocks: knocks(9e18)}, 0, maxKnocks},
		{"negative knocks count nothing", prev(report.Report{Knocks: knocks(40)}), report.Report{Knocks: knocks(-9e18)}, 0, 0},
	}
	for _, c := range cases {
		deploys, knocked := Deltas(c.before, c.report)
		if deploys != c.deploys || knocked != c.knocks {
			t.Errorf("%s: deploys %d, knocks %d, want %d, %d", c.name, deploys, knocked, c.deploys, c.knocks)
		}
	}
}

func TestReportAndTotals(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := watcher.MakeTables(database); err != nil {
		t.Fatal(err)
	}
	c := New(database)
	now := time.Now().UTC()
	lastYear := time.Date(now.Year()-1, 6, 1, 12, 0, 0, 0, time.UTC)

	first := report.Report{Server: "prod", Apps: apps(map[string]int{"shop": 3}), Knocks: &report.Knocks{Total: 100}}
	if err := c.Report(nil, time.Time{}, first, lastYear); err != nil {
		t.Fatal(err)
	}
	second := report.Report{Server: "prod", Apps: apps(map[string]int{"shop": 5, "blog": 1}), Knocks: &report.Knocks{Total: 130}}
	if err := c.Report(&first, lastYear, second, now); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES ('w1', 'prod', ?, ?, 0)`, string(raw), now.Unix()); err != nil {
		t.Fatal(err)
	}
	totals, err := c.Totals(now)
	if err != nil {
		t.Fatal(err)
	}
	want := Totals{
		Deploys: Period{Month: 3, Year: 3, Total: 3},
		Knocks:  Period{Month: 30, Year: 30, Total: 30},
		Servers: 1, Apps: 2,
	}
	if totals != want {
		t.Errorf("totals = %+v, want %+v", totals, want)
	}
	if later, _ := c.Totals(now.Add(11 * time.Minute)); later.Servers != 0 || later.Apps != 0 {
		t.Errorf("a silent server still counts: %+v", later)
	}

	// A report right after the last one counts nothing; the next in time
	// counts what it held.
	third := report.Report{Server: "prod", Apps: apps(map[string]int{"shop": 6, "blog": 1}), Knocks: &report.Knocks{Total: 140}}
	if err := c.Report(&second, now, third, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if soon, _ := c.Totals(now); soon.Deploys.Total != 3 || soon.Knocks.Total != 30 {
		t.Errorf("a report too soon counted: %+v", soon)
	}
	if err := c.Report(&second, now, third, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if later, _ := c.Totals(now.Add(time.Minute)); later.Deploys.Total != 4 || later.Knocks.Total != 40 {
		t.Errorf("the report after the gap: %+v", later)
	}
}
