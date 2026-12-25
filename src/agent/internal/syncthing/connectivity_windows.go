package syncthing

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var getConnectivity = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetNetworkConnectivityHint")

func connectivityHint() string {
	if getConnectivity.Find() != nil {
		return "unknown"
	}
	// Windows SDK nldef.h, NL_NETWORK_CONNECTIVITY_HINT.
	var hint struct {
		Level, Cost                          uint32
		ApproachingLimit, OverLimit, Roaming byte
	}
	if code, _, _ := getConnectivity.Call(uintptr(unsafe.Pointer(&hint))); code != 0 {
		return "unknown"
	}
	switch hint.Level {
	case 1:
		return "offline"
	case 2, 4:
		return "limited"
	case 3:
		return "online"
	}
	return "unknown"
}
