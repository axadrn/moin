package service

import (
	"database/sql"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/report"
)

const Deploys = "deploys"

const liveFor = 10 * time.Minute

const (
	maxDeploys = 10
	reportGap  = 30 * time.Second
)

type Counts struct {
	db *sql.DB
}

func NewCounts(db *sql.DB) *Counts {
	return &Counts{db: db}
}

func dayOf(t time.Time) string {
	return t.UTC().Format(time.DateOnly)
}

func (c *Counts) Sum(name string, from, to time.Time) (int64, error) {
	var n int64
	err := c.db.QueryRow(`SELECT coalesce(sum(n), 0) FROM counts WHERE name = ? AND day >= ? AND day <= ?`,
		name, dayOf(from), dayOf(to)).Scan(&n)
	return n, err
}

func (c *Counts) Totals(now time.Time) (model.Totals, error) {
	now = now.UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var t model.Totals
	var err error
	if t.Deploys.Month, err = c.Sum(Deploys, month, now); err != nil {
		return t, err
	}
	if t.Deploys.Total, err = c.Sum(Deploys, time.Time{}, now); err != nil {
		return t, err
	}
	err = c.db.QueryRow(`SELECT count(*), coalesce(sum(json_array_length(report, '$.apps')), 0) FROM reports WHERE received > ?`,
		now.Add(-liveFor).Unix()).Scan(&t.Servers, &t.Apps)
	return t, err
}

func Deltas(before *report.Report, r report.Report) (deploys int64) {
	if before == nil {
		return 0
	}
	numbers := make(map[string]int, len(before.Apps))
	for _, app := range before.Apps {
		numbers[app.Name] = max(app.Deploy, 0)
	}
	for _, app := range r.Apps {
		number := max(app.Deploy, 0)
		was, ok := numbers[app.Name]
		switch {
		case !ok && number > 0:
			deploys++
		case number > was:
			deploys += int64(min(number-was, maxDeploys))
		}
	}
	return deploys
}

func (c *Counts) Report(before *report.Report, at time.Time, r report.Report, now time.Time) error {
	if before == nil || now.Sub(at) < reportGap {
		return nil
	}
	deploys := Deltas(before, r)
	if deploys == 0 {
		return nil
	}
	_, err := c.db.Exec(`INSERT INTO counts (day, name, n) VALUES (?, ?, ?)
		ON CONFLICT (day, name) DO UPDATE SET n = n + excluded.n`, dayOf(now), Deploys, deploys)
	return err
}
