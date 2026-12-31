package tailnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

const sessionPort = "22002"

// Install once before the service starts accepting commands. The callback
// only cancels in-memory work and never re-enters the manager gate.
func (m *Manager) OnSessionRevoked(cancel func(string)) {
	m.onSessionRevoked = cancel
}

func (m *Manager) revokeSessions(device string) {
	if m.revocations == nil {
		m.revocations = make(map[string]uint64)
	}
	m.revocations[device]++
	if m.onSessionRevoked != nil {
		m.onSessionRevoked(device)
	}
}

var errSession = errors.New("无法核对本次会话的组网身份或连接。")

// Immutable, in-memory evidence only. Never expose owners, keys or addresses
// through the IPC or the invitation payload. A key rotation requires a new
// grant even when the node's stable ID did not change.
type sessionIdentity struct {
	id        tailcfg.NodeID
	user      tailcfg.UserID
	key       key.NodePublic
	tagged    bool
	addresses []netip.Addr
}

func sessionNode(peer *ipnstate.PeerStatus, addresses []netip.Addr) sessionIdentity {
	ips := slices.Clone(addresses)
	for i, ip := range ips {
		ips[i] = ip.Unmap()
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	return sessionIdentity{id: peer.NodeID, user: peer.UserID, key: peer.PublicKey, tagged: peer.IsTagged(), addresses: ips}
}

func (s sessionIdentity) same(other sessionIdentity) bool {
	return s.id == other.id && s.key == other.key && s.user == other.user && s.tagged == other.tagged && slices.Equal(s.addresses, other.addresses)
}

// These methods use only an earlier gate-protected snapshot. There is no
// fallback to a host listener, DNS resolution or a generic network dialer.
func (v *IdentityNetwork) ListenSessions() (net.Listener, error) {
	if v == nil || v.server == nil || v.client == nil || v.Self == "" || v.Tailnet == "" || len(v.sessionSelf.addresses) == 0 {
		return nil, errSession
	}
	listener, err := v.server.Listen("tcp", ":"+sessionPort)
	if err != nil {
		return nil, errSession
	}
	return listener, nil
}

func (v *IdentityNetwork) sessionAddress(node string) (netip.Addr, bool) {
	if v == nil || v.server == nil || v.client == nil || v.Self == "" || v.Tailnet == "" || node == "" || node == v.Self || !v.sessionDial[node] {
		return netip.Addr{}, false
	}
	for _, p := range v.Peers {
		if p.Node != node || !p.Online {
			continue
		}
		// Only the private map derived from the engine's peer status may
		// supply a destination. The public display slice is not authority.
		for _, ip := range v.sessionPeers[node].addresses {
			if v.NodeForIP(ip) == node {
				return ip, true
			}
		}
	}
	return netip.Addr{}, false
}

func (v *IdentityNetwork) DialSession(ctx context.Context, node string) (net.Conn, error) {
	return v.dialPort(ctx, node, sessionPort, 22002)
}

// The sharing service has its own port and protocol. Reuse the same node
// snapshot and address validation without extending the invite protocol.
func (v *IdentityNetwork) ListenSharing() (net.Listener, error) {
	if v == nil || v.server == nil || v.client == nil || v.Self == "" || v.Tailnet == "" || len(v.sessionSelf.addresses) == 0 {
		return nil, errSession
	}
	return v.server.Listen("tcp", ":22003")
}
func (v *IdentityNetwork) DialSharing(ctx context.Context, node string) (net.Conn, error) {
	return v.dialPort(ctx, node, "22003", 22003)
}
func (v *IdentityNetwork) dialPort(ctx context.Context, node, port string, expected uint16) (net.Conn, error) {
	ip, ok := v.sessionAddress(node)
	if !ok {
		return nil, errSession
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	conn, err := v.server.Dial(ctx, "tcp", net.JoinHostPort(ip.String(), port))
	if err != nil {
		return nil, errSession
	}
	remote, e1 := netip.ParseAddrPort(conn.RemoteAddr().String())
	local, e2 := netip.ParseAddrPort(conn.LocalAddr().String())
	if e1 != nil || e2 != nil || remote.Addr().Unmap() != ip || remote.Port() != expected || !slices.Contains(v.sessionSelf.addresses, local.Addr().Unmap()) {
		conn.Close()
		return nil, errSession
	}
	return conn, nil
}

// VerifySession runs under the manager gate. The remote address must come
// from the authenticated socket, and device from the verified TLS certificate.
// For a scoped invite a newly created binding may be reused for the same claim.
// A speed test always needs an existing, unrevoked binding.
func (m *Manager) VerifySession(ctx context.Context, view *IdentityNetwork, node, device string, addr netip.Addr, owned bool) bool {
	if ctx.Err() != nil || view == nil || device == "" || node == "" || node == view.Self || addr.Zone() != "" ||
		view.NodeForIP(addr) != node || view.revocations[device] != m.revocations[device] {
		return false
	}
	bound, ok := m.IdentityTarget(view, device)
	if !ok || bound != node && (!owned || bound != "") {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	now, err := m.IdentityNetwork(check)
	if err != nil || !view.SameNode(now) || now.NodeForIP(addr) != node || !view.sessionPeers[node].same(now.sessionPeers[node]) {
		return false
	}
	if !view.sessionPeerAllowed(node, owned) || !now.sessionPeerAllowed(node, owned) {
		return false
	}
	for id, entry := range m.bindings {
		if id != device && entry.Scope.Self == now.Self && entry.Scope.Tailnet == now.Tailnet && entry.Node == node {
			return false
		}
	}
	// WhoIs is queried on this app's local tsnet client. Never trust a
	// node or user identifier carried in the other endpoint's message.
	owner, err := m.client.WhoIs(check, addr.Unmap().String())
	if err != nil || owner == nil || owner.Node == nil || check.Err() != nil {
		return false
	}
	p := now.sessionPeers[node]
	n := owner.Node
	if string(n.StableID) != node || n.ID != p.id || n.User != p.user || n.Key != p.key || n.Sharer != 0 || (!n.KeyExpiry.IsZero() && !n.KeyExpiry.After(time.Now())) {
		return false
	}
	return !owned || now.owner != 0 && n.User == now.owner && owner.UserProfile != nil && owner.UserProfile.ID == now.owner && len(n.Tags) == 0
}

func (v *IdentityNetwork) sessionPeerAllowed(node string, owned bool) bool {
	for _, peer := range v.Peers {
		if peer.Node == node {
			return peer.Online && (!owned || peer.sameOwner && v.owner != 0 && v.sessionPeers[node].user == v.owner)
		}
	}
	return false
}
