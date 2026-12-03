//go:build windows

package syncthing

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"
	"unsafe"
)

var (
	ipHelper         = syscall.NewLazyDLL("iphlpapi.dll")
	extendedTCPTable = ipHelper.NewProc("GetExtendedTcpTable")
	bestInterfaceFor = ipHelper.NewProc("GetBestInterfaceEx")
)

func checkHostRoute(_ context.Context, pid int, target netip.AddrPort) hostRoute {
	return hostRoute{
		Interface:   routeInterface(target.Addr()),
		TCP:         tcpSocketMatches(pid, target, syscall.AF_INET) || tcpSocketMatches(pid, target, syscall.AF_INET6),
		SystemProxy: windowsUserProxy(),
	}
}

func routeInterface(address netip.Addr) string {
	var index uint32
	var status uintptr
	if address.Is4() {
		sockaddr := syscall.RawSockaddrInet4{Family: syscall.AF_INET, Addr: address.As4()}
		status, _, _ = bestInterfaceFor.Call(uintptr(unsafe.Pointer(&sockaddr)), uintptr(unsafe.Pointer(&index)))
	} else {
		sockaddr := syscall.RawSockaddrInet6{Family: syscall.AF_INET6, Addr: address.As16()}
		status, _, _ = bestInterfaceFor.Call(uintptr(unsafe.Pointer(&sockaddr)), uintptr(unsafe.Pointer(&index)))
	}
	if status == 0 {
		if adapter, err := net.InterfaceByIndex(int(index)); err == nil {
			return adapter.Name
		}
	}
	return ""
}

func tcpSocketMatches(pid int, target netip.AddrPort, family uintptr) bool {
	const (
		ownerPIDConnections = 4
		stateEstablished    = 5
		maxTableBytes       = 16 << 20
	)
	var size uint32
	status, _, _ := extendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, family, ownerPIDConnections, 0)
	for attempts := 0; attempts < 3 && status == uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) && size >= 4 && size <= maxTableBytes; attempts++ {
		buffer := make([]byte, int(size))
		status, _, _ = extendedTCPTable.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)), 0, family, ownerPIDConnections, 0)
		if status != 0 || size > uint32(len(buffer)) || size < 4 {
			continue
		}
		// MIB_TCPROW_OWNER_PID and MIB_TCP6ROW_OWNER_PID use network-order ports
		// and addresses, with DWORD state and process ID in host byte order.
		rowSize, remote, addressSize, port, state, owner := 24, 12, 4, 16, 0, 20
		if family == syscall.AF_INET6 {
			rowSize, remote, addressSize, port, state, owner = 56, 24, 16, 44, 48, 52
		}
		rows := int(binary.LittleEndian.Uint32(buffer[:4]))
		if rows > (int(size)-4)/rowSize {
			return false
		}
		for i := range rows {
			row := buffer[4+i*rowSize : 4+(i+1)*rowSize]
			if binary.LittleEndian.Uint32(row[state:]) != stateEstablished || binary.LittleEndian.Uint32(row[owner:]) != uint32(pid) || binary.BigEndian.Uint16(row[port:]) != target.Port() {
				continue
			}
			address, ok := netip.AddrFromSlice(row[remote : remote+addressSize])
			if ok && address.Unmap() == target.Addr() {
				return true
			}
		}
	}
	return false
}

func windowsUserProxy() *bool {
	keyName, _ := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, keyName, 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return nil
	}
	defer syscall.RegCloseKey(key)
	name, _ := syscall.UTF16PtrFromString("ProxyEnable")
	var value [4]byte
	size := uint32(len(value))
	var kind uint32
	if syscall.RegQueryValueEx(key, name, nil, &kind, &value[0], &size) != nil || kind != syscall.REG_DWORD || size != uint32(len(value)) {
		return nil
	}
	enabled := binary.LittleEndian.Uint32(value[:]) != 0
	return &enabled
}
