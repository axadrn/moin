// Package counts keeps the numbers moin cloud shows on the landing page:
// sums over everyone, by day in UTC. No number about one customer leaves
// it.
package counts

import (
	"database/sql"
	"time"

	"github.com/axadrn/moin/internal/report"
)

// The names of the counts.
const (
	Deploys = "deploys"
	Knocks  = "knocks"
)

// liveFor is how long a server counts as running after its last report.
const liveFor = 10 * time.Minute

// What one report can add at most. A daemon reports once a minute and
// never comes near these, so a report that says more is not believed.
const (
	maxDeploys = 10      // per app
	maxKnocks  = 100_000 // per server
	// A report this soon after the one before counts nothing.
	reportGap = 30 * time.Second
)

// Counts are the counts in the database.
type Counts struct {
	db *sql.DB
}

// New keeps the counts in db.
func New(db *sql.DB) *Counts {
	return &Counts{db: db}
}

// dayOf is the day of t in UTC, as the table keeps it: 2026-11-27.
func dayOf(t time.Time) string {
	return t.UTC().Format(time.DateOnly)
}

// add adds n to the count name on the day of day.
func add(tx *sql.Tx, day time.Time, name string, n int64) error {
	if n <= 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO counts (day, name, n) VALUES (?, ?, ?)
		ON CONFLICT (day, name) DO UPDATE SET n = n + excluded.n`, dayOf(day), name, n)
	return err
}

// Sum is the count name from the day of from to the day of to, both in.
func (c *Counts) Sum(name string, from, to time.Time) (int64, error) {
	var n int64
	err := c.db.QueryRow(`SELECT coalesce(sum(n), 0) FROM counts WHERE name = ? AND day >= ? AND day <= ?`,
		name, dayOf(from), dayOf(to)).Scan(&n)
	return n, err
}

// Period is one count this month, this year and in all.
type Period struct {
	Month int64 `json:"month"`
	Year  int64 `json:"year"`
	Total int64 `json:"total"`
}

// Totals are the numbers of the landing page: deploys and knocks over
// time, and the servers and apps that run now.
type Totals struct {
	Deploys Period `json:"deploys"`
	Knocks  Period `json:"knocks"`
	// Servers reported in the last 10 minutes; Apps are their apps.
	Servers int64 `json:"servers"`
	Apps    int64 `json:"apps"`
}

// Totals are the numbers of the landing page at now.
func (c *Counts) Totals(now time.Time) (Totals, error) {
	now = now.UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	year := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	var t Totals
	for _, count := range []struct {
		name   string
		period *Period
	}{{Deploys, &t.Deploys}, {Knocks, &t.Knocks}} {
		var err error
		if count.period.Month, err = c.Sum(count.name, month, now); err != nil {
			return t, err
		}
		if count.period.Year, err = c.Sum(count.name, year, now); err != nil {
			return t, err
		}
		if count.period.Total, err = c.Sum(count.name, time.Time{}, now); err != nil {
			return t, err
		}
	}
	err := c.db.QueryRow(`SELECT count(*), coalesce(sum(json_array_length(report, '$.apps')), 0) FROM reports WHERE received > ?`,
		now.Add(-liveFor).Unix()).Scan(&t.Servers, &t.Apps)
	return t, err
}

// Deltas are what a report adds to the counts after the report before:
// each increase of an app's release number is a deploy, and a new app
// counts its first release once. Knocks are the increase of the total;
// a lower total is a reset, and the new total counts. The first report
// of a server (before is nil) counts nothing: it only sets where
// counting starts, so a watcher that starts fresh never counts old
// deploys or knocks twice. A negative number counts as 0, an app adds
// at most maxDeploys and a report at most maxKnocks.
func Deltas(before *report.Report, r report.Report) (deploys, knocks int64) {
	if before == nil {
		return 0, 0
	}
	releases := make(map[string]int, len(before.Apps))
	for _, app := range before.Apps {
		releases[app.Name] = max(app.Release, 0)
	}
	for _, app := range r.Apps {
		release := max(app.Release, 0)
		was, ok := releases[app.Name]
		switch {
		case !ok && release > 0:
			deploys++
		case release > was:
			deploys += int64(min(release-was, maxDeploys))
		}
	}
	if r.Knocks != nil {
		now := max(r.Knocks.Total, 0)
		var was int64
		if before.Knocks != nil {
			was = max(before.Knocks.Total, 0)
		}
		if now >= was {
			knocks = now - was
		} else {
			knocks = now
		}
	}
	return deploys, min(knocks, maxKnocks)
}

// Report counts what r adds after the report before, which came at at.
// The first report of a server (before is nil) counts nothing, and a
// report less than reportGap after the one before counts nothing.
func (c *Counts) Report(before *report.Report, at time.Time, r report.Report, now time.Time) error {
	if before == nil || now.Sub(at) < reportGap {
		return nil
	}
	deploys, knocked := Deltas(before, r)
	if deploys == 0 && knocked == 0 {
		return nil
	}
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := add(tx, now, Deploys, deploys); err != nil {
		return err
	}
	if err := add(tx, now, Knocks, knocked); err != nil {
		return err
	}
	return tx.Commit()
}
