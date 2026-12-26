package syncthing

import (
	"context"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"synccat/agent/internal/network"
)

// LANSamples is read-only and never probes the network. For users who have
// not opted in, only the existing connections are needed; the shared-space
// requirement is checked again on opt-in via RouteSample.
func (m *Manager) LANSamples(ctx context.Context, peers []string) (map[string]network.RouteSample, error) {
	var provider NetworkProvider = m.engineAPI
	snapshot, err := provider.connections(ctx)
	if err != nil {
		return nil, err
	}
	samples := make(map[string]network.RouteSample)
	for _, id := range peers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		peer, ok := snapshot.Connections[id]
		if ok && peer.Connected && !peer.Paused {
			samples[id] = m.connectionSample(ctx, id, peer, "")
		}
	}
	return samples, nil
}

// RouteSample uses the same authenticated engine connection and observed
// bridge mapping as the topology page. Discovery alone never proves a path.
func (m *Manager) RouteSample(ctx context.Context, id, candidate string) (network.RouteSample, error) {
	var provider NetworkProvider = m.engineAPI
	snapshot, err := provider.connections(ctx)
	var result network.RouteSample
	if err != nil {
		return result, err
	}
	peer, ok := snapshot.Connections[id]
	if !ok {
		return result, errUnavailable
	}
	result = m.connectionSample(ctx, id, peer, candidate)
	if peer.Paused {
		return result, nil
	}
	if count := m.DiscoveredAddresses(ctx, id); count != nil && *count > 0 {
		result.NativeAvailable = true
	}
	spaces, err := m.spaces(ctx, false)
	if err != nil {
		return result, err
	}
	for _, space := range spaces {
		if space.Paused || space.MarkerName == pendingMarker {
			continue
		}
		for _, member := range space.Members {
			if member.DeviceID != id {
				continue
			}
			result.Shared = true
			if peer.Connected {
				return result, nil
			}
			var counts struct{ NeedItems, NeedDeletes, NeedTotalItems int64 }
			// Even offline a peer may have a cached index. No pending work and a
			// quiet socket must never be treated as a failed transfer.
			q := url.Values{"folder": {space.ID}, "device": {id}}
			if m.rest(ctx, "GET", "db/completion?"+q.Encode(), nil, &counts) == nil && (counts.NeedItems > 0 || counts.NeedDeletes > 0) {
				result.Pending = true
				return result, nil
			}
			// The local need count is not peer-specific. In a multi-peer
			// folder it might be entirely attributable to a different device.
			other := slices.ContainsFunc(space.Members, func(v folderMember) bool { return v.DeviceID != id && v.DeviceID != m.device })
			if !other && m.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(space.ID), nil, &counts) == nil && counts.NeedTotalItems > 0 {
				result.Pending = true
				return result, nil
			}
		}
	}
	return result, ctx.Err()
}

func (m *Manager) connectionSample(ctx context.Context, id string, peer peerConnection, candidate string) network.RouteSample {
	result := network.RouteSample{Paused: peer.Paused, Connected: peer.Connected}
	if peer.Paused {
		return result
	}
	direct := m.cmd != nil && m.cmd.Process != nil && proxyEndpoint(m.cmd.Environ()) == ""
	if direct {
		if saved, e := netip.ParseAddrPort(candidate); e == nil && saved.Port() != 0 {
			result.CandidateOnLink = physicalLAN(saved.Addr())
		}
	}
	if !peer.Connected {
		return result
	}
	active := peer.mainConnection()
	result.Channel = m.devicePath(id, active.Address, active.Type)
	result.Started = active.StartedAt
	result.Bytes = active.InBytes + active.OutBytes
	// Do not learn ephemeral inbound ports or a peer's loopback bridge.
	if direct && result.Channel == "tcp" && (active.Type == "tcp-server" || active.Type == "tcp-client") && !active.StartedAt.IsZero() && ctx.Err() == nil {
		addr, e := netip.ParseAddrPort(active.Address)
		if e == nil && addr.Port() != 0 && addr.Addr().Zone() == "" {
			if local := physicalSocketAddress(m.cmd.Process.Pid, addr); local.IsValid() {
				result.PhysicalLocal, result.PhysicalPeer = local, addr.Addr().Unmap()
				if strings.HasSuffix(active.Type, "-client") {
					result.LocalTCP = addr.String()
				}
			}
		}
	}
	return result
}
