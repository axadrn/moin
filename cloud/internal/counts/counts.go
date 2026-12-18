package counts

import (
	"database/sql"
	"time"

	"github.com/axadrn/moin/internal/report"
)

const (
	Deploys = "deploys"
	Knocks  = "knocks"
)

const liveFor = 10 * time.Minute

const (
	maxDeploys = 10
	maxKnocks  = 100_000
	reportGap  = 30 * time.Second
)

type Counts struct {
	db *sql.DB
}

func New(db *sql.DB) *Counts {
	return &Counts{db: db}
}

func dayOf(t time.Time) string {
	return t.UTC().Format(time.DateOnly)
}

func add(tx *sql.Tx, day time.Time, name string, n int64) error {
	if n <= 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO counts (day, name, n) VALUES (?, ?, ?)
		ON CONFLICT (day, name) DO UPDATE SET n = n + excluded.n`, dayOf(day), name, n)
	return err
}

func (c *Counts) Sum(name string, from, to time.Time) (int64, error) {
	var n int64
	err := c.db.QueryRow(`SELECT coalesce(sum(n), 0) FROM counts WHERE name = ? AND day >= ? AND day <= ?`,
		name, dayOf(from), dayOf(to)).Scan(&n)
	return n, err
}

type Period struct {
	Month int64 `json:"month"`
	Year  int64 `json:"year"`
	Total int64 `json:"total"`
}

type Totals struct {
	Deploys Period `json:"deploys"`
	Knocks  Period `json:"knocks"`
	Servers int64  `json:"servers"`
	Apps    int64  `json:"apps"`
}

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
