//go:build windows

package syncthing

import (
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/windows"
)

// A private destination by itself could be reached via a tunnel. Require
// the OS-selected Ethernet/WLAN adapter to be physical, connected, and on
// the same prefix. The caller also verifies the engine's own TCP socket.
func physicalLAN(ip netip.Addr) bool {
	return onPhysicalInterface(ip, netip.Addr{})
}

func physicalSocketAddress(pid int, target netip.AddrPort) netip.Addr {
	if !target.Addr().Unmap().IsPrivate() {
		return netip.Addr{}
	}
	local := tcpSocketLocal(pid, target, syscall.AF_INET)
	if !local.IsValid() {
		local = tcpSocketLocal(pid, target, syscall.AF_INET6)
	}
	if local.IsPrivate() && onPhysicalInterface(target.Addr(), local) {
		return local
	}
	return netip.Addr{}
}

func onPhysicalInterface(ip, local netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsPrivate() || ip.IsLoopback() {
		return false
	}
	name := routeInterface(ip)
	if name == "" {
		return false
	}
	adapter, err := net.InterfaceByName(name)
	if err != nil || adapter.Flags&net.FlagUp == 0 || adapter.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return false
	}
	row := windows.MibIfRow2{InterfaceIndex: uint32(adapter.Index)}
	if windows.GetIfEntry2Ex(0, &row) != nil || row.InterfaceAndOperStatusFlags&3 != 1 || row.OperStatus != 1 || row.Type != 6 && row.Type != 71 {
		return false
	}
	addresses, err := adapter.Addrs()
	if err != nil {
		return false
	}
	for _, item := range addresses {
		prefix, e := netip.ParsePrefix(item.String())
		if e == nil && prefix.Bits() > 0 && prefix.Addr() != ip && (!local.IsValid() || prefix.Addr() == local) && prefix.Contains(ip) {
			return true
		}
	}
	return false
}
