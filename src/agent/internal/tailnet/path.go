package tailnet

import (
	"context"
	"maps"
	"net/netip"
	"strings"

	"tailscale.com/ipn/ipnstate"
)

// CapturePaths takes a read-only copy on the request loop. One status call
// supplies paths for all concurrently observed bridge connections.
func (m *Manager) CapturePaths() func(context.Context, map[string]struct{}) map[string]string {
	client, bindings := m.client, maps.Clone(m.bindings)
	for device := range m.autoBlocked {
		delete(bindings, device)
	}
	return func(ctx context.Context, devices map[string]struct{}) map[string]string {
		if client == nil || len(devices) == 0 {
			return nil
		}
		status, err := client.Status(ctx)
		if err != nil {
			return nil
		}
		scope, authorized := scopeOf(status)
		if !authorized {
			return nil
		}
		peers := make(map[string]*ipnstate.PeerStatus, len(status.Peer))
		for _, peer := range status.Peer {
			if peer != nil && len(peer.TailscaleIPs) > 0 {
				peers[string(peer.ID)] = peer
			}
		}
		paths := make(map[string]string, len(devices))
		for device := range devices {
			if entry, found := bindings[device]; found && entry.Scope == scope {
				paths[device] = peerPath(peers[entry.Node]).Transport
			}
		}
		return paths
	}
}

type PathObservation struct {
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
}

func (m *Manager) ObservedPath(ctx context.Context, device string) PathObservation {
	entry, found := m.activeBinding(device)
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
