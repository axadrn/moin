package protocol

import (
	"net/netip"
	"strings"
)

type DeployStart struct {
	App        string   `json:"app"`
	Number     int      `json:"number"`
	SourceFile string   `json:"-"`
	Commit     string   `json:"-"`
	Folder     string   `json:"-"`
	Manifest   string   `json:"-"`
	Message    string   `json:"-"`
	Catalog    string   `json:"catalog,omitempty"`
	FromNumber int      `json:"from_number,omitempty"`
	Image      string   `json:"image,omitempty"`
	Domains    *Domains `json:"domains,omitempty"`
	NoBackup   bool     `json:"no_backup,omitempty"`
	Pull       bool     `json:"pull,omitempty"`
	Source     string   `json:"-"`
	ImageName  string   `json:"-"`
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
