package daemon

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"testing"
	"time"
)

func TestRunsOutSoon(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		left time.Duration
		want bool
	}{
		{"Let's Encrypt", 89 * day, false},
		{"renewed in time", 30 * day, false},
		{"not renewed", 13 * day, true},
		{"run out", -day, true},
		{"TRAEFIK DEFAULT CERT", 5 * day, false},
	} {
		certificate := &x509.Certificate{Subject: pkix.Name{CommonName: tc.name}, NotAfter: now.Add(tc.left)}
		if got := runsOutSoon(certificate, now); got != tc.want {
			t.Errorf("%s with %s left: got %v, want %v", tc.name, tc.left, got, tc.want)
		}
	}
}
