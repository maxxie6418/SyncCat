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
	return tcpSocketLocal(pid, target, family).IsValid()
}

func tcpSocketLocal(pid int, target netip.AddrPort, family uintptr) netip.Addr {
	const (
		ownerPIDConnections = 4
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
		return socketTableLocal(buffer[:size], pid, target, family == syscall.AF_INET6)
	}
	return netip.Addr{}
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
