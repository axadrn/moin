package netutil

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

var (
	sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")
	thisNetwork        = netip.MustParsePrefix("0.0.0.0/8")

	ErrInvalidURL = errors.New("is not a valid URL")
	ErrNotHTTPS   = errors.New("must start with https:// (http:// only to this machine)")
)

func IsPublicIP(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !sharedAddressSpace.Contains(addr) && !thisNetwork.Contains(addr)
}

func ParsePublicIP(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || !IsPublicIP(addr) {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func IsLocalhost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()
}

func CheckHTTPSOrLocalhost(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" {
		return ErrInvalidURL
	}
	if parsed.Scheme == "https" || parsed.Scheme == "http" && IsLocalhost(parsed.Hostname()) {
		return nil
	}
	return ErrNotHTTPS
}
