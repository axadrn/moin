package daemon

import (
	"net"
	"net/netip"

	"github.com/axadrn/moin/internal/netutil"
)

func publicAddresses() []string {
	var addresses []string
	for _, probe := range [][2]string{{"udp4", "1.1.1.1:53"}, {"udp6", "[2606:4700:4700::1111]:53"}} {
		conn, err := net.Dial(probe[0], probe[1])
		if err != nil {
			continue
		}
		local, ok := conn.LocalAddr().(*net.UDPAddr)
		conn.Close()
		if !ok {
			continue
		}
		address, ok := netip.AddrFromSlice(local.IP)
		if ok && netutil.IsPublicIP(address) {
			addresses = append(addresses, address.Unmap().String())
		}
	}
	return addresses
}
