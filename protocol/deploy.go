package protocol

import (
	"net/netip"
	"strings"
)

type DeployStart struct {
	App        string   `json:"app"`
	Number     int      `json:"number"`
	SourceFile string   `json:"-"`
	Folder     string   `json:"-"`
	Tree       string   `json:"-"`
	Manifest   string   `json:"-"`
	Message    string   `json:"-"`
	Tag        string   `json:"-"`
	FromNumber int      `json:"from_number,omitempty"`
	Domains    *Domains `json:"domains,omitempty"`
	NoBackup   bool     `json:"no_backup,omitempty"`
	Source     string   `json:"-"`
}

type Domains struct {
	Domains   []string            `json:"domains,omitempty"`
	Services  map[string][]string `json:"services,omitempty"`
	Instant   string              `json:"instant,omitempty"`
	InstantIP string              `json:"instant_ip,omitempty"`
}

func InstantHost(app, ip, provider string) string {
	address, err := netip.ParseAddr(ip)
	if err != nil || !address.Is4() || provider != "sslip.io" || app == "" {
		return ""
	}
	return app + "." + strings.ReplaceAll(address.String(), ".", "-") + "." + provider
}
