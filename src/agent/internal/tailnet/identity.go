package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tailscale.com/atomicfile"
	"tailscale.com/client/local"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

const identityPort = "22001"

var errIdentity = errors.New("设备或 Tailnet 身份已变化，无法自动绑定。")

// IdentityNetwork is a snapshot captured under the manager gate. Only the
// snapshot, never the Manager, is used for the handshake outside that gate.
type IdentityNetwork struct {
	owner         tailcfg.UserID
	sessionSelf   sessionIdentity
	sessionPeers  map[string]sessionIdentity
	sessionDial   map[string]bool
	revocations   map[string]uint64
	Self, Tailnet string
	Peers         []IdentityPeer
	server        *tsnet.Server
	client        *local.Client
	addresses     map[netip.Addr]string
	names         map[string]string
}

type IdentityPeer struct {
	sameOwner  bool
	Node, Name string
	Addresses  []netip.Addr
	Online     bool
	IsSyncCat  bool // discovery hint only, never evidence of identity
}

func (m *Manager) IdentityNetwork(ctx context.Context) (*IdentityNetwork, error) {
	if m.server == nil || m.client == nil {
		return nil, nil
	}
	status, err := m.peerStatus(ctx)
	if err != nil {
		return nil, err
	}
	scope, valid := scopeOf(status)
	now := time.Now()
	if !valid || status.Self.Expired || status.Self.KeyExpiry != nil && !status.Self.KeyExpiry.IsZero() && !status.Self.KeyExpiry.After(now) {
		return nil, nil
	}
	view := &IdentityNetwork{
		Self: scope.Self, Tailnet: scope.Tailnet, server: m.server, client: m.client,
		addresses: make(map[netip.Addr]string), names: make(map[string]string),
		sessionSelf: sessionNode(status.Self, status.TailscaleIPs), sessionPeers: make(map[string]sessionIdentity),
		revocations: maps.Clone(m.revocations), sessionDial: make(map[string]bool),
	}
	view.owner = accountOwner(status, status.Self, now)
	for _, peer := range status.Peer {
		if peer == nil || peer.ID == "" || string(peer.ID) == scope.Self || !peer.InNetworkMap ||
			peer.ShareeNode || peer.AltSharerUserID != 0 || peer.Expired ||
			peer.KeyExpiry != nil && !peer.KeyExpiry.IsZero() && !peer.KeyExpiry.After(now) {
			continue
		}
		item := IdentityPeer{Node: string(peer.ID), Name: peerName(peer), Online: peer.Online}
		item.sameOwner = view.owner != 0 && accountOwner(status, peer, now) == view.owner
		item.IsSyncCat = strings.HasPrefix(strings.ToLower(peer.HostName), "synccat-") ||
			strings.HasPrefix(strings.ToLower(item.Name), "synccat-")
		if _, duplicate := view.names[item.Node]; duplicate {
			return nil, errIdentity
		}
		for _, addr := range peer.TailscaleIPs {
			addr = addr.Unmap()
			if !tsaddr.IsTailscaleIP(addr) || addr.Zone() != "" || addr == tsaddr.TailscaleServiceIP() ||
				addr == tsaddr.TailscaleServiceIPv6() || slices.Contains(status.TailscaleIPs, addr) {
				continue
			}
			if previous := view.addresses[addr]; previous != "" {
				if previous != item.Node {
					return nil, errIdentity
				}
				continue
			}
			view.addresses[addr] = item.Node
			item.Addresses = append(item.Addresses, addr)
		}
		if len(item.Addresses) != 0 {
			view.names[item.Node] = item.Name
			view.Peers = append(view.Peers, item)
			view.sessionPeers[item.Node] = sessionNode(peer, item.Addresses)
			if item.Online && item.sameOwner && item.IsSyncCat {
				view.sessionDial[item.Node] = true
			}
		}
	}
	for device, entry := range m.bindings {
		if entry.Scope == scope && !m.autoBlocked[device] {
			view.sessionDial[entry.Node] = true
		}
	}
	if m.bindingError != nil || m.blockError != nil {
		view.sessionDial = nil
	}
	slices.SortFunc(view.Peers, func(a, b IdentityPeer) int { return strings.Compare(a.Node, b.Node) })
	return view, nil
}

func (view *IdentityNetwork) SameNode(other *IdentityNetwork) bool {
	return view != nil && other != nil && view.server == other.server && view.client == other.client &&
		view.Self == other.Self && view.Tailnet == other.Tailnet && view.owner == other.owner && view.sessionSelf.same(other.sessionSelf)
}

func (view *IdentityNetwork) NodeForIP(ip netip.Addr) string {
	return view.addresses[ip.Unmap()]
}

func (view *IdentityNetwork) Listen() (net.Listener, error) {
	return view.server.Listen("tcp", ":"+identityPort)
}

func (view *IdentityNetwork) Dial(ctx context.Context, ip netip.Addr) (net.Conn, error) {
	if view.NodeForIP(ip) == "" {
		return nil, errIdentity
	}
	return view.server.Dial(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), identityPort))
}

// IdentityTarget allows a new association or a proof for the existing node.
// A binding from a previous login is never silently replaced.
func (m *Manager) IdentityTarget(view *IdentityNetwork, device string) (string, bool) {
	if view == nil || m.server == nil || m.client == nil || m.server != view.server || m.client != view.client ||
		device == "" || m.bindingError != nil || m.blockError != nil || m.autoBlocked[device] {
		return "", false
	}
	entry, found := m.bindings[device]
	if !found {
		return "", true
	}
	if _, visible := view.names[entry.Node]; !visible || entry.Scope.Self != view.Self || entry.Scope.Tailnet != view.Tailnet {
		return "", false
	}
	return entry.Node, true
}

// BindIdentity runs under the gate after the caller has verified the paired
// device certificate and both node IDs. Never change the selected route here.
func (m *Manager) BindIdentity(ctx context.Context, view *IdentityNetwork, device string, addr netip.Addr) (bool, error) {
	target, allowed := m.IdentityTarget(view, device)
	if !allowed {
		return false, errIdentity
	}
	node := view.NodeForIP(addr)
	if node == "" || target != "" && target != node {
		return false, errIdentity
	}
	current, err := m.IdentityNetwork(ctx)
	if err != nil {
		return false, err
	}
	if !view.SameNode(current) || current.NodeForIP(addr) != node {
		return false, errIdentity
	}
	scope := nodeScope{Self: current.Self, Tailnet: current.Tailnet}
	for id, entry := range m.bindings {
		if id != device && entry.Scope == scope && entry.Node == node {
			return false, errIdentity
		}
	}
	if target == node {
		return false, nil
	}
	entry := binding{Scope: scope, Node: node, Name: current.names[node], Auto: true}
	if err := m.saveBinding(device, &entry); err != nil {
		return false, err
	}
	return true, nil
}

func (m *Manager) loadIdentityBlocks() {
	data, err := os.ReadFile(filepath.Join(m.root, "identity-blocked.json"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	invalid := err != nil || json.Unmarshal(data, &m.autoBlocked) != nil || m.autoBlocked == nil
	for id, blocked := range m.autoBlocked {
		invalid = invalid || id == "" || !blocked
	}
	if invalid {
		m.autoBlocked = nil
		m.blockError = errors.New("无法读取手动解绑记录，已暂停自动绑定。")
	}
}

func (m *Manager) setIdentityBlocked(device string, blocked bool) error {
	if m.autoBlocked[device] == blocked {
		return nil
	}
	if m.blockError != nil {
		return m.blockError
	}
	updated := make(map[string]bool, len(m.autoBlocked)+1)
	maps.Copy(updated, m.autoBlocked)
	if blocked {
		updated[device] = true
	} else {
		delete(updated, device)
	}
	data, err := json.Marshal(updated)
	if err != nil || atomicfile.WriteFile(filepath.Join(m.root, "identity-blocked.json"), data, 0600) != nil {
		return errors.New("无法保存手动解绑记录。")
	}
	m.autoBlocked = updated
	return nil
}

// Unbind preserves an explicit opt-out. Record it before dropping the binding
// so that an interrupted write cannot let a later proof recreate the binding.
func (m *Manager) Unbind(device string) error {
	if device == "" || !m.CanEditNativeAddress(device) {
		return errors.New("请先切回原生通道，再解除绑定。")
	}
	if err := m.setIdentityBlocked(device, true); err != nil {
		return err
	}
	return m.forgetBinding(device)
}
