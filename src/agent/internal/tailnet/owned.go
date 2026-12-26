package tailnet

import (
	"context"
	"net/netip"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

// Owner information is for local eligibility checks only. Neither the login
// name nor the numeric user ID is sent to the UI or an invitation recipient.
func accountOwner(status *ipnstate.Status, peer *ipnstate.PeerStatus, now time.Time) tailcfg.UserID {
	if peer == nil || peer.ID == "" || peer.UserID == 0 || peer.IsTagged() || peer.Expired ||
		peer.ShareeNode || peer.AltSharerUserID != 0 ||
		peer.KeyExpiry != nil && !peer.KeyExpiry.IsZero() && !peer.KeyExpiry.After(now) {
		return 0
	}
	if profile, ok := status.User[peer.UserID]; !ok || profile.ID != peer.UserID {
		return 0
	}
	return peer.UserID
}

type OwnedTarget struct {
	view *IdentityNetwork
	peer IdentityPeer
}

func (t OwnedTarget) Node() string { return t.peer.Node }
func (t OwnedTarget) Name() string { return t.peer.Name }

// A candidate may be presented for a new invitation. This does not establish
// a SyncCat identity or authorize pairing. Already bound nodes use sharing.
func (m *Manager) OwnedTargets(ctx context.Context) ([]OwnedTarget, error) {
	view, err := m.IdentityNetwork(ctx)
	if err != nil || view == nil {
		return nil, err
	}
	if m.bindingError != nil || m.blockError != nil {
		return nil, errIdentity
	}
	bound := map[string]bool{}
	for _, entry := range m.bindings {
		if entry.Scope.Self == view.Self && entry.Scope.Tailnet == view.Tailnet {
			bound[entry.Node] = true
		}
	}
	var targets []OwnedTarget
	for _, peer := range view.Peers {
		if peer.sameOwner && peer.Online && peer.IsSyncCat && !bound[peer.Node] {
			targets = append(targets, OwnedTarget{view, peer})
		}
	}
	return targets, nil
}

// Re-check ownership even when the address and the stable node ID did not
// change. Only an independently authenticated device ID may be passed here.
func (m *Manager) VerifyOwnedTarget(ctx context.Context, target OwnedTarget, addr netip.Addr, device string) bool {
	if target.view == nil || !target.peer.sameOwner || target.view.NodeForIP(addr) != target.Node() {
		return false
	}
	bound, ok := m.IdentityTarget(target.view, device)
	if !ok || (bound != "" && bound != target.Node()) {
		return false
	}
	current, err := m.IdentityNetwork(ctx)
	if err != nil || !target.view.SameNode(current) || current.NodeForIP(addr) != target.Node() ||
		target.view.owner == 0 || current.owner != target.view.owner {
		return false
	}
	for id, entry := range m.bindings {
		if id != device && entry.Scope.Self == current.Self && entry.Scope.Tailnet == current.Tailnet && entry.Node == target.Node() {
			return false
		}
	}
	for _, peer := range current.Peers {
		if peer.Node == target.Node() {
			return peer.sameOwner && peer.Online
		}
	}
	return false
}
