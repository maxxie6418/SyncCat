package syncthing

import (
	"encoding/binary"
	"net/netip"
)

// Windows MIB_TCPROW_OWNER_PID and MIB_TCP6ROW_OWNER_PID store addresses
// and ports in network byte order, but state and PID as little-endian DWORDs.
// Reject ambiguity when more than one local address could be the source.
func socketTableLocal(table []byte, pid int, target netip.AddrPort, ipv6 bool) netip.Addr {
	const established = 5
	if len(table) < 4 || pid <= 0 || !target.IsValid() || target.Port() == 0 {
		return netip.Addr{}
	}
	width, local, remote, n, port, state, owner := 24, 4, 12, 4, 16, 0, 20
	if ipv6 {
		width, local, remote, n, port, state, owner = 56, 0, 24, 16, 44, 48, 52
	}
	rows := int(binary.LittleEndian.Uint32(table[:4]))
	if rows < 0 || rows > (len(table)-4)/width {
		return netip.Addr{}
	}
	var result netip.Addr
	for i := range rows {
		row := table[4+i*width : 4+(i+1)*width]
		if binary.LittleEndian.Uint32(row[state:]) != established || binary.LittleEndian.Uint32(row[owner:]) != uint32(pid) || binary.BigEndian.Uint16(row[port:]) != target.Port() {
			continue
		}
		peer, ok := netip.AddrFromSlice(row[remote : remote+n])
		if !ok || peer.Unmap() != target.Addr().Unmap() {
			continue
		}
		addr, ok := netip.AddrFromSlice(row[local : local+n])
		if !ok || addr.IsUnspecified() || result.IsValid() && result != addr.Unmap() {
			return netip.Addr{}
		}
		result = addr.Unmap()
	}
	return result
}
