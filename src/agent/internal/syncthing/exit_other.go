//go:build !windows

package syncthing

import (
	"context"
	"net/netip"
)

func checkHostRoute(context.Context, int, netip.AddrPort) hostRoute { return hostRoute{} }
