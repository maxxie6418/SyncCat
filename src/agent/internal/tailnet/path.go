package tailnet

import (
	"context"
	"net/netip"
	"strings"

	"tailscale.com/ipn/ipnstate"
)

type PathObservation struct {
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
}

func (m *Manager) ObservedPath(ctx context.Context, device string) PathObservation {
	entry, found := m.bindings[device]
	if !found {
		return PathObservation{}
	}
	status, err := m.peerStatus(ctx)
	if err != nil {
		return PathObservation{}
	}
	scope, authorized := scopeOf(status)
	if !authorized || scope != entry.Scope {
		return PathObservation{}
	}
	return peerPath(knownPeer(status, entry.Node))
}

// Tailscale's relay region can also be present on direct connections. Use an
// active peer's actual endpoint first, then its peer relay or DERP region.
func peerPath(peer *ipnstate.PeerStatus) PathObservation {
	if peer == nil || !peer.Active {
		return PathObservation{}
	}
	if peer.CurAddr != "" {
		if address, err := netip.ParseAddrPort(peer.CurAddr); err == nil {
			return PathObservation{Transport: "direct", Endpoint: address.String()}
		}
		return PathObservation{}
	}
	if peer.PeerRelay != "" {
		endpoint, _, _ := strings.Cut(peer.PeerRelay, ":vni:")
		if address, err := netip.ParseAddrPort(endpoint); err == nil {
			return PathObservation{Transport: "peer-relay", Endpoint: address.String()}
		}
		return PathObservation{Transport: "peer-relay"}
	}
	if peer.Relay != "" {
		return PathObservation{Transport: "derp", Region: peer.Relay}
	}
	return PathObservation{}
}
