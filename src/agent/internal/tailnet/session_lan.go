package tailnet

import (
	"context"
	"net/netip"
	"time"

	"synccat/agent/internal/network"
	"synccat/agent/internal/syncthing"
	"tailscale.com/net/tsaddr"
)

func physicalPair(s network.RouteSample) bool {
	a, b := s.PhysicalLocal, s.PhysicalPeer
	return s.Channel == "tcp" && s.Connected && !s.Paused && !s.Started.IsZero() &&
		a.IsPrivate() && b.IsPrivate() && a != b && a.BitLen() == b.BitLen() && a.Zone() == "" && b.Zone() == "" &&
		!tsaddr.IsTailscaleIP(a) && !tsaddr.IsTailscaleIP(b)
}

// SessionLAN is a gate-protected path check, not authorization to start a
// transfer. The caller must independently revalidate the TLS and Tailnet
// session, peer binding and both users' consent before opening a listener.
func (m *Manager) SessionLAN(ctx context.Context, engine *syncthing.Manager, device string) (local, remote netip.Addr, ok bool) {
	if engine == nil {
		return
	}
	return m.sessionLAN(ctx, engine, device)
}

type sessionLANEngine interface {
	network.LANProvider
	PeerRouting(context.Context, string) ([]string, bool, error)
}

func (m *Manager) sessionLAN(ctx context.Context, engine sessionLANEngine, device string) (local, remote netip.Addr, ok bool) {
	entry, bound := m.activeBinding(device)
	mem := m.strategy[device]
	if !bound || entry.Route != nil || m.bindingError != nil || m.blockError != nil || mem == nil || !physicalPair(mem.sample) {
		return
	}
	_, paused, err := engine.PeerRouting(ctx, device)
	if err != nil || paused {
		return
	}
	fresh, err := engine.LANSamples(ctx, []string{device})
	if err != nil || ctx.Err() != nil || !mem.matchesLAN(fresh[device], time.Now()) {
		return
	}
	return mem.sample.PhysicalLocal, mem.sample.PhysicalPeer, true
}

func (mem *routeMemory) matchesLAN(s network.RouteSample, now time.Time) bool {
	return mem != nil && now.Sub(mem.last) >= 0 && now.Sub(mem.last) < 20*time.Second &&
		physicalPair(s) && physicalPair(mem.sample) && s.Started.Equal(mem.sample.Started) &&
		(s.Bytes > mem.sample.Bytes || mem.physical && s.Bytes == mem.sample.Bytes) &&
		s.PhysicalLocal == mem.sample.PhysicalLocal && s.PhysicalPeer == mem.sample.PhysicalPeer
}
