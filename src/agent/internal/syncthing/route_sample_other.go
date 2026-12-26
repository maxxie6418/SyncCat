//go:build !windows

package syncthing

import "net/netip"

// A container NIC cannot establish which physical host route carried TCP.
func physicalLAN(netip.Addr) bool                          { return false }
func physicalSocketAddress(int, netip.AddrPort) netip.Addr { return netip.Addr{} }
