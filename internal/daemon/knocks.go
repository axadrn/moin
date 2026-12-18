package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/report"
)

var knockPorts = report.KnockPorts

const knockOther = report.KnockOther

func knockNames() []string {
	names := []string{}
	for _, knock := range knockPorts {
		names = append(names, knock.Name)
	}
	return append(names, knockOther)
}

func knockCounter(name string) string { return "knock_" + strings.ReplaceAll(name, "-", "_") }

func countKnocks(ctx context.Context, dir string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		counters, err := readCounters(ctx)
		if err != nil || len(counters) == 0 {
			continue
		}
		if err := saveKnocks(dir, time.Now(), counters); err != nil {
			slog.Error("count the knocks", "error", err)
		}
	}
}

func readCounters(ctx context.Context) (map[string]int64, error) {
	if !tableLoaded(ctx) {
		return nil, nil
	}
	out, err := exec.CommandContext(ctx, "nft", "-j", "reset", "counters", "table", "inet", firewallTable).Output()
	if err != nil {
		return nil, err
	}
	return parseCounters(out)
}

func parseCounters(out []byte) (map[string]int64, error) {
	var listed struct {
		Nftables []struct {
			Counter *struct {
				Name    string `json:"name"`
				Packets int64  `json:"packets"`
			} `json:"counter"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, err
	}
	counters := map[string]int64{}
	for _, item := range listed.Nftables {
		if item.Counter == nil {
			continue
		}
		if name, ok := strings.CutPrefix(item.Counter.Name, "knock_"); ok {
			counters[strings.ReplaceAll(name, "_", "-")] = item.Counter.Packets
		}
	}
	return counters, nil
}

const minutesPerDay = 24 * 60

func saveKnocks(dir string, at time.Time, counts map[string]int64) error {
	db, err := openState(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	minute := at.Unix() / 60
	for name, count := range counts {
		if count == 0 {
			continue
		}
		_, err = tx.Exec(`INSERT INTO knocks (minute, name, count) VALUES (?, ?, ?)
ON CONFLICT (minute, name) DO UPDATE SET count = count + excluded.count`, minute, name, count)
		if err != nil {
			return err
		}
	}
	before := minute - 2*minutesPerDay
	before -= before % minutesPerDay
	_, err = tx.Exec(`INSERT INTO knocks (minute, name, count)
SELECT minute - minute % ?1, name, SUM(count) FROM knocks WHERE minute < ?2 AND minute % ?1 != 0 GROUP BY 1, 2
ON CONFLICT (minute, name) DO UPDATE SET count = count + excluded.count`, minutesPerDay, before)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM knocks WHERE minute < ?2 AND minute % ?1 != 0`, minutesPerDay, before); err != nil {
		return err
	}
	return tx.Commit()
}

type Knocks struct {
	Since time.Time    `json:"since,omitzero"`
	All   KnockCount   `json:"all"`
	Names []KnockCount `json:"names"`
}

type KnockCount struct {
	Name      string  `json:"name"`
	Hour      int64   `json:"hour"`
	Today     int64   `json:"today"`
	Week      int64   `json:"week"`
	Year      int64   `json:"year"`
	Total     int64   `json:"total"`
	PerMinute float64 `json:"per_minute"`
}

func KnocksHere(dir string) (Knocks, error) {
	return countKnocksAt(dir, time.Now())
}

func countKnocksAt(dir string, now time.Time) (Knocks, error) {
	knocks := Knocks{All: KnockCount{Name: "all"}, Names: []KnockCount{}}
	db, err := openState(dir)
	if err != nil {
		return knocks, err
	}
	defer db.Close()
	minute := func(t time.Time) int64 { return t.Unix() / 60 }
	year, month, day := now.Date()
	rows, err := db.Query(`SELECT name,
  SUM(CASE WHEN minute > ? THEN count ELSE 0 END),
  SUM(CASE WHEN minute >= ? THEN count ELSE 0 END),
  SUM(CASE WHEN minute > ? THEN count ELSE 0 END),
  SUM(CASE WHEN minute >= ? THEN count ELSE 0 END),
  SUM(count),
  SUM(CASE WHEN minute > ? THEN count ELSE 0 END),
  MIN(minute)
FROM knocks GROUP BY name`,
		minute(now.Add(-time.Hour)),
		minute(time.Date(year, month, day, 0, 0, 0, 0, now.Location())),
		minute(now.AddDate(0, 0, -7)),
		minute(time.Date(year, 1, 1, 0, 0, 0, 0, now.Location())),
		minute(now.Add(-10*time.Minute)))
	if err != nil {
		return knocks, err
	}
	defer rows.Close()
	var allLastTen int64
	for rows.Next() {
		var count KnockCount
		var lastTen, first int64
		if err := rows.Scan(&count.Name, &count.Hour, &count.Today, &count.Week, &count.Year, &count.Total, &lastTen, &first); err != nil {
			return knocks, err
		}
		count.PerMinute = float64(lastTen) / 10
		allLastTen += lastTen
		since := time.Unix(first*60, 0).UTC()
		if knocks.Since.IsZero() || since.Before(knocks.Since) {
			knocks.Since = since
		}
		knocks.Names = append(knocks.Names, count)
		all := &knocks.All
		all.Hour, all.Today, all.Week, all.Year, all.Total = all.Hour+count.Hour, all.Today+count.Today, all.Week+count.Week, all.Year+count.Year, all.Total+count.Total
		all.PerMinute = float64(allLastTen) / 10
	}
	slices.SortFunc(knocks.Names, func(a, b KnockCount) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name))
	})
	return knocks, rows.Err()
}

func knocksToday(dir string) int64 {
	knocks, err := KnocksHere(dir)
	if err != nil {
		return 0
	}
	return knocks.All.Today
}

func knocksReport(dir string) *report.Knocks {
	knocks, err := KnocksHere(dir)
	if err != nil || knocks.All.Total == 0 {
		return nil
	}
	r := &report.Knocks{Today: knocks.All.Today, Year: knocks.All.Year, Total: knocks.All.Total, TodayByName: map[string]int64{}}
	for _, count := range knocks.Names {
		if count.Today > 0 {
			r.TodayByName[count.Name] = count.Today
		}
	}
	return r
}
