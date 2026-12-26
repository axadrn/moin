package state

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/human"
)

type GroupedCloudDomain struct {
	Name   string
	OK     bool
	Note   string
	HasWWW bool
	Uptime *CloudUptimeView
}

func AppSourceLabel(origin, catalog, version string) string {
	if catalog != "" && (origin == "" || origin == "catalog") {
		return "catalog · " + strings.TrimSpace(catalog+" "+version)
	}
	return cmp.Or(origin, "laptop")
}

func FollowLabel(f FollowView) string {
	label := ""
	switch {
	case f.Image != "":
		label = f.Image
	case f.Branch != "":
		label = f.Branch + " · " + f.Repo
	case f.Repo != "":
		label = f.Repo
	default:
		return "off"
	}
	if f.Path != "" {
		label += " (" + f.Path + ")"
	}
	return label
}

func CloudPlanLabel(c CloudView) string {
	if c.TrialDaysLeft > 0 {
		return "Trial, " + human.Counted(c.TrialDaysLeft, "day", "days") + " left"
	}
	return cmp.Or(c.Plan, c.Status, "active")
}

func CloudPlanShort(c CloudView) string {
	if c.TrialDaysLeft > 0 {
		return strconv.Itoa(c.TrialDaysLeft) + "d trial"
	}
	return cmp.Or(c.Plan, "active")
}

func CloudOutageTarget(server, domain string) string {
	if domain != "" {
		return domain + " (" + server + ")"
	}
	return server
}

func FormatUptime(u *CloudUptimeView) string {
	if u == nil {
		return ""
	}
	return human.Uptime(u.D30)
}

func FormatUptimeWindows(u *CloudUptimeView) string {
	if u == nil {
		return ""
	}
	return "24h " + human.Uptime(u.H24) + " · 7d " + human.Uptime(u.D7) + " · 30d " + human.Uptime(u.D30) + " · 90d " + human.Uptime(u.D90)
}

func CloudDomainNote(d CloudDomainView) string {
	checked := d.Checked
	if checked == "" && !d.CheckedAt.IsZero() {
		checked = human.Ago(d.CheckedAt, time.Now())
	}
	label := d.State
	code := strconv.Itoa(d.StatusCode)
	switch {
	case d.OK && d.StatusCode > 0:
		label = code
	case d.OK && label == "":
		label = "up"
	case !d.OK && label == "" && d.StatusCode > 0:
		label = "HTTP " + code
	case !d.OK && label == "":
		label = "down"
	case !d.OK && d.StatusCode > 0 && !strings.Contains(label, code):
		label += " (" + code + ")"
	}
	if checked == "" {
		return label
	}
	if label == "" {
		return checked
	}
	return label + " · " + checked
}

func GroupCloudDomains(domains []CloudDomainView) []GroupedCloudDomain {
	apexIndex := make(map[string]int, len(domains))
	var out []GroupedCloudDomain
	var wwws []CloudDomainView
	for _, d := range domains {
		if strings.HasPrefix(d.Name, "www.") {
			wwws = append(wwws, d)
			continue
		}
		apexIndex[d.Name] = len(out)
		out = append(out, GroupedCloudDomain{
			Name:   d.Name,
			OK:     d.OK,
			Note:   CloudDomainNote(d),
			Uptime: d.Uptime,
		})
	}
	for _, w := range wwws {
		apex := strings.TrimPrefix(w.Name, "www.")
		idx, ok := apexIndex[apex]
		if !ok {
			out = append(out, GroupedCloudDomain{
				Name:   w.Name,
				OK:     w.OK,
				Note:   CloudDomainNote(w),
				Uptime: w.Uptime,
			})
			continue
		}
		out[idx].HasWWW = true
		if out[idx].Uptime == nil && w.Uptime != nil {
			out[idx].Uptime = w.Uptime
		}
		if !w.OK && out[idx].OK {
			out[idx].OK = false
			out[idx].Note = "www: " + CloudDomainNote(w)
		}
	}
	return out
}

func CloudDomainSummary(domains []CloudDomainView) string {
	grouped := GroupCloudDomains(domains)
	if len(grouped) == 0 {
		return "no sites"
	}
	down := 0
	for _, d := range grouped {
		if !d.OK {
			down++
		}
	}
	if down > 0 {
		return strconv.Itoa(down) + " down · " + human.Counted(len(grouped), "site", "sites")
	}
	return human.Counted(len(grouped), "site", "sites") + " up"
}

func CloudServerState(s CloudServerView) string {
	if s.State != "" {
		return s.State
	}
	if s.Reported != "" {
		return "last report " + s.Reported
	}
	return "connected"
}

func FilterCloudOutages(outages []CloudOutageView, server string) []CloudOutageView {
	var out []CloudOutageView
	for _, o := range outages {
		if o.Server == server {
			out = append(out, o)
		}
	}
	return out
}

func FilterCloudBackups(backups []CloudBackupView, server string) []CloudBackupView {
	var out []CloudBackupView
	for _, b := range backups {
		if b.Server == server {
			out = append(out, b)
		}
	}
	return out
}

func CountCloudBackupApps(backups []CloudBackupView) int {
	seen := make(map[string]struct{}, len(backups))
	for _, b := range backups {
		seen[b.Server+"\x00"+b.App+"\x00"+b.Database] = struct{}{}
	}
	return len(seen)
}

func HeartbeatState(lastPing time.Time, down bool) string {
	switch {
	case down:
		return "overdue"
	case lastPing.IsZero():
		return "waiting"
	default:
		return "ok"
	}
}

func OutageTime(started, ended time.Time, now time.Time) string {
	if started.IsZero() {
		return ""
	}
	if !ended.IsZero() {
		return human.Duration(ended.Sub(started)) + " · " + human.Ago(ended, now)
	}
	return human.Ago(started, now)
}
