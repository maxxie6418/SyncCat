// Package network contains the observations shared by transport adapters.
// No addresses from this internal interface are exposed in diagnostics.
package network

import (
	"context"
	"net/netip"
	"time"
)

type RouteProvider interface {
	RouteSample(context.Context, string, string) (RouteSample, error)
}

// Passive observation does not need discovery or the per-space transfer
// queue. A single connection snapshot covers all unconfigured peers.
type LANProvider interface {
	LANSamples(context.Context, []string) (map[string]RouteSample, error)
}

type RouteSample struct {
	Connected, Paused, Shared, Pending bool
	Channel                            string
	// Only a confirmed physical TCP client connection has a LAN endpoint.
	LocalTCP string
	// Physical endpoint addresses cover TCP servers too. Their ephemeral
	// client port is not a reusable target for automatic route selection.
	PhysicalLocal, PhysicalPeer netip.Addr
	Started                     time.Time
	Bytes                       int64
	CandidateOnLink             bool
	NativeAvailable             bool
}
