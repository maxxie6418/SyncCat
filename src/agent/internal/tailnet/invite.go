package tailnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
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
	if m.server == nil || !added {
		return nil
	}
	status, err := m.peerStatus(ctx)
	if err != nil {
		return err
	}
	if _, valid := scopeOf(status); !valid {
		return errors.New("等待 Tailnet 确认已加入设备的网络身份。")
	}
	for _, peer := range status.Peer {
		if peer != nil && slices.Contains(peer.TailscaleIPs, addr) {
			if err := m.Bind(ctx, device, string(peer.ID)); err != nil {
				return err
			}
			return m.SetRoute(ctx, engine, device, "tailnet")
		}
	}
	return errors.New("邀请已授权，等待当前 Tailnet 识别对端节点。")
}
