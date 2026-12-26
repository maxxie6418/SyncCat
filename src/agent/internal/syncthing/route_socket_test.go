package syncthing

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestSessionSocketTable(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		local := netip.MustParseAddr("192.168.1.4")
		peer := netip.MustParseAddrPort("192.168.1.11:50800")
		width, source, destination, port, state, pid := 24, 4, 12, 16, 0, 20
		if ipv6 {
			local = netip.MustParseAddr("fd88::4")
			peer = netip.MustParseAddrPort("[fd88::11]:50800")
			width, source, destination, port, state, pid = 56, 0, 24, 44, 48, 52
		}
		table := make([]byte, 4+width*2)
		binary.LittleEndian.PutUint32(table, 1)
		row := table[4 : 4+width]
		copy(row[source:], local.AsSlice())
		copy(row[destination:], peer.Addr().AsSlice())
		binary.BigEndian.PutUint16(row[port:], peer.Port())
		binary.LittleEndian.PutUint32(row[state:], 5)
		binary.LittleEndian.PutUint32(row[pid:], 132)
		if socketTableLocal(table, 132, peer, ipv6) != local || socketTableLocal(table, 133, peer, ipv6).IsValid() || socketTableLocal(table[:4+width-1], 132, peer, ipv6).IsValid() {
			t.Fatal("wrong owner or bad row length")
		}
		row[state] = 3
		if socketTableLocal(table, 132, peer, ipv6).IsValid() {
			t.Fatal("not established")
		}
		row[state] = 5
		binary.LittleEndian.PutUint32(table, 2)
		copy(table[4+width:], row)
		table[4+width+source]++
		if socketTableLocal(table, 132, peer, ipv6).IsValid() {
			t.Fatal("ambiguous source address")
		}
	}
}
