package provider

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/axadrn/moin/internal/netutil"
)

func checkServerIP(providerName, raw string) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || addr.Zone() != "" {
		return "", fmt.Errorf("%s did not return a valid public IP address", providerName)
	}
	addr = addr.Unmap()
	if !netutil.IsPublicIP(addr) {
		return "", fmt.Errorf("%s returned a private or unsafe IP address (%s)", providerName, addr.String())
	}
	return addr.String(), nil
}
