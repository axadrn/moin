package state

import "testing"

func TestGroupCloudDomainsMergesWWWAndSurfacesFailure(t *testing.T) {
	domains := []CloudDomainView{
		{Name: "www.example.com", OK: true, StatusCode: 200, Checked: "10s ago"},
		{Name: "example.com", OK: true, StatusCode: 200, Checked: "12s ago"},
		{Name: "broken.example.com", OK: true, StatusCode: 200, Checked: "8s ago"},
		{Name: "www.broken.example.com", OK: false, StatusCode: 502, Checked: "5s ago"},
		{Name: "www.only.example.com", OK: true, StatusCode: 200, Checked: "15s ago"},
	}

	got := GroupCloudDomains(domains)
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3 (%+v)", len(got), got)
	}

	if got[0].Name != "example.com" || !got[0].HasWWW || !got[0].OK {
		t.Fatalf("got[0] = %+v, want example.com with HasWWW=true OK=true", got[0])
	}
	if got[1].Name != "broken.example.com" || !got[1].HasWWW || got[1].OK {
		t.Fatalf("got[1] = %+v, want broken.example.com with HasWWW=true OK=false", got[1])
	}
	if got[1].Note != "www: HTTP 502 · 5s ago" {
		t.Fatalf("got[1].Note = %q, want %q", got[1].Note, "www: HTTP 502 · 5s ago")
	}
	if got[2].Name != "www.only.example.com" || got[2].HasWWW || !got[2].OK {
		t.Fatalf("got[2] = %+v, want orphan www.only.example.com", got[2])
	}

	if summary := CloudDomainSummary(domains); summary != "1 down · 3 sites" {
		t.Fatalf("CloudDomainSummary = %q, want %q", summary, "1 down · 3 sites")
	}
}

func TestCountCloudBackupApps(t *testing.T) {
	backups := []CloudBackupView{
		{Server: "prod-01", App: "crm", Database: "postgres"},
		{Server: "prod-01", App: "crm", Database: "postgres"},
		{Server: "prod-01", App: "umami", Database: "postgres"},
		{Server: "prod-02", App: "crm", Database: "postgres"},
	}
	if got := CountCloudBackupApps(backups); got != 3 {
		t.Fatalf("CountCloudBackupApps = %d, want 3", got)
	}
}
