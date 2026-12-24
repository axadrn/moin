package state

import (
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
}

func CloudDomainNote(d CloudDomainView) string {
	checked := d.Checked
	if checked == "" && !d.CheckedAt.IsZero() {
		checked = human.Ago(d.CheckedAt, time.Now())
	}
	label := d.State
	if d.OK {
		if d.StatusCode > 0 {
			label = strconv.Itoa(d.StatusCode)
		} else if label == "" {
			label = "up"
		}
	} else {
		if label == "" {
			if d.StatusCode > 0 {
				label = "HTTP " + strconv.Itoa(d.StatusCode)
			} else {
				label = "down"
			}
		} else if d.StatusCode > 0 && !strings.Contains(label, strconv.Itoa(d.StatusCode)) {
			label += " (" + strconv.Itoa(d.StatusCode) + ")"
		}
	}
	if checked != "" {
		if label == "" {
			return checked
		}
		return label + " · " + checked
	}
	return label
}

func GroupCloudDomains(domains []CloudDomainView) []GroupedCloudDomain {
	apexSet := make(map[string]int, len(domains))
	var out []GroupedCloudDomain
	var wwws []CloudDomainView
	for _, d := range domains {
		if strings.HasPrefix(d.Name, "www.") {
			wwws = append(wwws, d)
			continue
		}
		apexSet[d.Name] = len(out)
		out = append(out, GroupedCloudDomain{
			Name: d.Name,
			OK:   d.OK,
			Note: CloudDomainNote(d),
		})
	}
	for _, w := range wwws {
		apex := strings.TrimPrefix(w.Name, "www.")
		if idx, ok := apexSet[apex]; ok {
			out[idx].HasWWW = true
			if !w.OK && out[idx].OK {
				out[idx].OK = false
				out[idx].Note = "www: " + CloudDomainNote(w)
			}
			continue
		}
		out = append(out, GroupedCloudDomain{
			Name: w.Name,
			OK:   w.OK,
			Note: CloudDomainNote(w),
		})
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
		return strconv.Itoa(down) + " down · " + strconv.Itoa(len(grouped)) + " sites"
	}
	if len(grouped) == 1 {
		return "1 site up"
	}
	return strconv.Itoa(len(grouped)) + " sites up"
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
