package tailnet

import (
	"context"
	"net/netip"
)

type inviteIdentityKey struct{}
type inviteIdentity struct {
	view *IdentityNetwork
	node string
	ip   netip.Addr
}

// CaptureInvite pins the tsnet instance under the manager gate. Listeners
// outlive a single invitation, so resolve each accepted connection against
// that same client's current peer map, never a later login's client.
func (m *Manager) CaptureInvite(ctx context.Context, listener bool) func(context.Context, netip.Addr) context.Context {
	pinned := Manager{client: m.client, server: m.server}
	var dialView *IdentityNetwork
	if !listener {
		dialView, _ = pinned.IdentityNetwork(ctx)
	}
	return func(ctx context.Context, ip netip.Addr) context.Context {
		view := dialView
		if listener {
			view, _ = pinned.IdentityNetwork(ctx)
		}
		id := inviteIdentity{view: view, ip: ip.Unmap()}
		if view != nil {
			id.node = view.NodeForIP(ip)
		}
		return context.WithValue(ctx, inviteIdentityKey{}, id)
	}
}

// VerifyInvite checks the same authenticated network and peer before a grant.
func (m *Manager) VerifyInvite(ctx context.Context, addr netip.Addr) bool {
	id, ok := ctx.Value(inviteIdentityKey{}).(inviteIdentity)
	if !ok || id.node == "" || addr.Unmap() != id.ip {
		return false
	}
	current, err := m.IdentityNetwork(ctx)
	return err == nil && id.view.SameNode(current) && current.NodeForIP(addr) == id.node
}

// BindInvite calls this with the status it will use for the actual write.
func validInviteTarget(ctx context.Context, m *Manager, scope nodeScope, node string, addr netip.Addr) bool {
	id, ok := ctx.Value(inviteIdentityKey{}).(inviteIdentity)
	if !ok {
		return true // Direct in-process callers without an invitation transport.
	}
	return id.view != nil && id.view.client == m.client && id.view.server == m.server &&
		scope.Self == id.view.Self && scope.Tailnet == id.view.Tailnet &&
		id.node != "" && id.node == node && addr.Unmap() == id.ip
}
