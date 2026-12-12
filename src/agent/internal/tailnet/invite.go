package tailnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"

	"tailscale.com/ipn/ipnstate"
)

func InviteSyncPort() uint16 {
	port, _ := strconv.ParseUint(syncPort, 10, 16)
	return uint16(port)
}

func (m *Manager) ListenInvite(ctx context.Context, port string) (net.Listener, netip.Addr, error) {
	status := m.Status(ctx)
	if m.server == nil || status.State != "connected" {
		return nil, netip.Addr{}, nil
	}
	addr, err := netip.ParseAddr(status.Address)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	listener, err := m.server.Listen("tcp", ":"+port)
	return listener, addr, err
}

// InviteDialer captures a node only while the caller holds the agent gate.
func (m *Manager) InviteDialer(ctx context.Context) func(context.Context, string, string) (net.Conn, error) {
	if m.server == nil || m.Status(ctx).State != "connected" {
		return nil
	}
	return m.server.Dial
}

func (m *Manager) BindInvite(ctx context.Context, engine RouteEngine, device string, addr netip.Addr, added bool) error {
	if !added {
		return nil
	}
	// Unbind persists the opt-out before removing the binding. It takes
	// precedence even when a failed removal left the old binding on disk.
	if m.blockError != nil || m.autoBlocked[device] {
		return m.blockError
	}
	if m.server == nil {
		return errors.New("空间已登记，请在 Tailnet 恢复连接后重试绑定。")
	}
	addresses, paused, err := engine.PeerRouting(ctx, device)
	if err != nil {
		return err
	}
	if apply, err := m.inviteRouteNeedsApply(device, addresses, paused); err != nil || !apply {
		return err
	}
	status, err := m.peerStatus(ctx)
	if err != nil {
		return err
	}
	scope, valid := scopeOf(status)
	if !valid {
		return errors.New("等待 Tailnet 确认已加入设备的网络身份。")
	}
	var target *ipnstate.PeerStatus
	for _, peer := range status.Peer {
		if peer != nil && slices.Contains(peer.TailscaleIPs, addr) {
			if target != nil || !validInviteTarget(ctx, m, scope, string(peer.ID), addr) {
				return errIdentity
			}
			target = peer
		}
	}
	if target == nil {
		return errors.New("邀请已授权，等待当前 Tailnet 识别对端节点。")
	}
	if apply, err := m.prepareInviteBinding(device, scope, target); err != nil || !apply {
		return err
	}
	return m.selectTailnet(ctx, engine, device, m.bindings[device], addresses, paused)
}

func (m *Manager) inviteRouteNeedsApply(device string, addresses []string, paused bool) (bool, error) {
	if m.bindingError != nil {
		return false, m.bindingError
	}
	r := m.bindings[device].Route
	if r != nil && (r.Pending || r.Resume || r.Restore) {
		// Retry our own interrupted transition, even if the engine already
		// accepted the temporary pause or the new bridge address.
		if r.Restore || !r.owns(addresses) || paused && !r.Resume {
			return false, errors.New("通道设置尚未完成，请核对设备暂停和地址设置后重试。")
		}
		return true, nil
	}
	// A newly paired device starts on dynamic discovery. Preserve any
	// subsequent user edits and any already settled bridge.
	return !paused && slices.Equal(addresses, []string{"dynamic"}), nil
}

func (m *Manager) prepareInviteBinding(device string, scope nodeScope, peer *ipnstate.PeerStatus) (bool, error) {
	previous, found := m.bindings[device]
	if !found {
		err := m.bindPeer(device, scope, peer, true)
		return err == nil, err
	}
	if previous.Scope != scope || previous.Node != string(peer.ID) {
		return false, errors.New("设备已有其他节点绑定，请到设备管理核对。")
	}
	// An empty route also describes an ordinary identity proof, a manual
	// binding or an explicit native selection. Only resume our own transition.
	r := previous.Route
	return previous.Auto && previous.InvitePending && (r == nil || (r.Pending || r.Resume) && !r.Restore), nil
}
