package daemon

import (
	"net"
	"net/netip"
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
		if ok && isPublic(address.Unmap()) {
			addresses = append(addresses, address.Unmap().String())
		}
	}
	return addresses
}

func isPublic(address netip.Addr) bool {
	return address.IsGlobalUnicast() && !address.IsPrivate() && !address.IsLoopback() && !isCGNAT(address)
}

func isCGNAT(address netip.Addr) bool {
	return netip.MustParsePrefix("100.64.0.0/10").Contains(address)
}
