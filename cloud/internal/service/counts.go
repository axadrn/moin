package service

import (
	"database/sql"
	"time"

	"github.com/axadrn/moin/internal/report"
)

const Deploys = "deploys"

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
