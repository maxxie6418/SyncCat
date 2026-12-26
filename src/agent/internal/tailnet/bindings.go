package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tailscale.com/atomicfile"
	"tailscale.com/ipn/ipnstate"
)

type nodeScope struct {
	Self    string `json:"self"`
	Tailnet string `json:"tailnet"`
}

type binding struct {
	Scope         nodeScope        `json:"scope"`
	Node          string           `json:"node"`
	Name          string           `json:"name"`
	Auto          bool             `json:"auto,omitempty"`
	InvitePending bool             `json:"invitePending,omitempty"`
	Route         *route           `json:"route,omitempty"`
	Preference    *routePreference `json:"preference,omitempty"`
}

// route journals the last native configuration and the listener configured in Syncthing.
type route struct {
	Native   []string `json:"native"`
	Endpoint string   `json:"endpoint"`
	Previous string   `json:"previous,omitempty"`
	Resume   bool     `json:"resume,omitempty"`
	Restore  bool     `json:"restore,omitempty"`
	Pending  bool     `json:"pending,omitempty"`
}

type Peer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Online  bool   `json:"online"`
}

type DeviceNetwork struct {
	Strategy           string `json:"strategy,omitempty"`
	StrategyState      string `json:"strategyState,omitempty"`
	StrategyReason     string `json:"strategyReason,omitempty"`
	LANEvidence        string `json:"lanEvidence,omitempty"`
	LANVerified        bool   `json:"lanVerified,omitempty"`
	Discovery          *int   `json:"discovery,omitempty"`
	Probe              string `json:"probe,omitempty"`
	TailnetAutoBound   bool   `json:"tailnetAutoBound,omitempty"`
	TailnetAutoBlocked bool   `json:"tailnetAutoBlocked,omitempty"`
	Authorized         bool   `json:"authorized"`
	Node               string `json:"node,omitempty"`
	Name               string `json:"name,omitempty"`
	Bound              bool   `json:"bound"`
	Route              string `json:"route"`
	Peers              []Peer `json:"peers"`
}

type PeerPresence struct {
	AutoBound   bool
	AutoBlocked bool
	Bound       bool
	Online      *bool
	Probe       string
}

// Keep an interrupted removal available for cleanup, but never present it
// to a bridge or observer as an active binding.
func (m *Manager) activeBinding(device string) (binding, bool) {
	entry, found := m.bindings[device]
	return entry, found && !m.autoBlocked[device]
}

// DevicePresence reads bound peers. True entries are eligible for a
// pending reachability probe. A missing Online value means presence is unknown.
func (m *Manager) DevicePresence(ctx context.Context, devices map[string]bool) map[string]PeerPresence {
	result := make(map[string]PeerPresence)
	bound := make(map[string]binding)
	for device := range devices {
		if entry, found := m.activeBinding(device); found {
			result[device] = PeerPresence{Bound: true, AutoBound: entry.Auto}
			bound[device] = entry
		} else if m.autoBlocked[device] {
			result[device] = PeerPresence{AutoBlocked: true}
		}
	}
	if len(bound) == 0 || m.bindingError != nil || m.client == nil {
		return result
	}
	status, err := m.peerStatus(ctx)
	if err != nil {
		return result
	}
	scope, authorized := scopeOf(status)
	if !authorized {
		return result
	}
	peers := make(map[string]*ipnstate.PeerStatus, len(status.Peer))
	for _, peer := range status.Peer {
		if peer != nil && len(peer.TailscaleIPs) > 0 && peer.TailscaleIPs[0].IsValid() {
			peers[string(peer.ID)] = peer
		}
	}
	targets := make(map[string]presenceTarget)
	for device, entry := range bound {
		if entry.Scope != scope {
			continue
		}
		peer := peers[entry.Node]
		if peer == nil {
			continue
		}
		online := peer.Online
		result[device] = PeerPresence{Bound: true, AutoBound: entry.Auto, Online: &online}
		if devices[device] {
			targets[device] = presenceTarget{scope: scope, node: entry.Node, address: peer.TailscaleIPs[0]}
		}
	}
	now := time.Now()
	m.presence.start(now, m.client, targets)
	for device, target := range targets {
		presence := result[device]
		presence.Probe = m.presence.status(now, device, target)
		result[device] = presence
	}
	return result
}

func scopeOf(status *ipnstate.Status) (nodeScope, bool) {
	if status == nil || status.Self == nil || status.CurrentTailnet == nil || displayStatus(status).State != "connected" {
		return nodeScope{}, false
	}
	network := string(status.CurrentTailnet.StableID)
	if network == "" {
		network = strings.ToLower(status.CurrentTailnet.MagicDNSSuffix)
	}
	scope := nodeScope{Self: string(status.Self.ID), Tailnet: network}
	return scope, scope.Self != "" && scope.Tailnet != ""
}

func knownPeer(status *ipnstate.Status, id string) *ipnstate.PeerStatus {
	for _, peer := range status.Peer {
		if peer != nil && string(peer.ID) == id && len(peer.TailscaleIPs) > 0 {
			return peer
		}
	}
	return nil
}

func peerName(peer *ipnstate.PeerStatus) string {
	if name := strings.TrimSuffix(peer.DNSName, "."); name != "" {
		return name
	}
	return peer.HostName
}

func (m *Manager) loadBindings() {
	data, err := os.ReadFile(filepath.Join(m.root, "bindings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(data, &m.bindings) != nil {
		m.bindings = nil
		m.bindingError = errors.New("无法读取 Tailnet 设备绑定，请核查应用数据目录。")
		return
	}
	for device, entry := range m.bindings {
		if device == "" || entry.Scope.Self == "" || entry.Scope.Tailnet == "" || entry.Node == "" ||
			entry.Route != nil && (entry.Route.Endpoint == "" || len(entry.Route.Native) == 0) || !validPreference(entry) {
			m.bindings = nil
			m.bindingError = errors.New("Tailnet 设备绑定格式有误，请核查应用数据目录。")
			return
		}
	}
}

func (m *Manager) saveBinding(device string, entry *binding) error {
	if m.bindingError != nil {
		return m.bindingError
	}
	updated := make(map[string]binding, len(m.bindings)+1)
	maps.Copy(updated, m.bindings)
	if entry == nil {
		delete(updated, device)
	} else {
		updated[device] = *entry
	}
	data, err := json.Marshal(updated)
	if err != nil || atomicfile.WriteFile(filepath.Join(m.root, "bindings.json"), data, 0600) != nil {
		return errors.New("无法保存 Tailnet 设备设置。")
	}
	previous := m.bindings[device]
	if entry == nil || entry.Scope != previous.Scope || entry.Node != previous.Node {
		if previous.Node != "" {
			// A quick unbind/rebind must not revive a pending invitation or
			// speed-test grant. Initial binding remains eligible for retries.
			m.revokeSessions(device)
		}
		delete(m.presence.entries, device)
		delete(m.strategy, device)
	}
	m.bindings = updated
	return nil
}

func (m *Manager) peerStatus(ctx context.Context) (*ipnstate.Status, error) {
	if m.client == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	status, err := m.client.Status(ctx)
	if err != nil {
		return nil, errors.New("无法读取 Tailnet 对端，请稍后重试。")
	}
	return status, nil
}

func (m *Manager) SelectedRoute(device string) string {
	if m.bindingError != nil {
		return ""
	}
	if entry, found := m.activeBinding(device); found && entry.Route != nil && !entry.Route.Restore {
		return "tailnet"
	}
	return "native"
}

// A native restore can still be pending even after SelectedRoute says native.
func (m *Manager) CanEditNativeAddress(device string) bool {
	return m.bindingError == nil && m.bindings[device].Route == nil && m.bindings[device].Preference == nil
}

func (m *Manager) DeviceNetwork(ctx context.Context, device string) (DeviceNetwork, error) {
	if m.bindingError != nil {
		return DeviceNetwork{}, m.bindingError
	}
	snapshot, err := m.peerStatus(ctx)
	if err != nil {
		return DeviceNetwork{}, err
	}
	current, authorized := scopeOf(snapshot)
	result := DeviceNetwork{Authorized: authorized, Route: m.SelectedRoute(device), Peers: []Peer{}}
	if entry, found := m.activeBinding(device); found {
		result.Node, result.Name = entry.Node, entry.Name
		result.Bound = authorized && entry.Scope == current
		result.TailnetAutoBound = entry.Auto
		m.describeStrategy(device, entry, &result)
	} else {
		result.TailnetAutoBlocked = m.autoBlocked[device]
	}
	if authorized {
		for _, peer := range snapshot.Peer {
			if peer == nil || peer.ID == "" || string(peer.ID) == current.Self || len(peer.TailscaleIPs) == 0 {
				continue
			}
			result.Peers = append(result.Peers, Peer{ID: string(peer.ID), Name: peerName(peer), Address: peer.TailscaleIPs[0].String(), Online: peer.Online})
		}
		slices.SortFunc(result.Peers, func(a, b Peer) int {
			if order := strings.Compare(a.Name, b.Name); order != 0 {
				return order
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
	return result, nil
}

func (m *Manager) Bind(ctx context.Context, device, node string) error {
	snapshot, err := m.peerStatus(ctx)
	if err != nil {
		return err
	}
	scope, ready := scopeOf(snapshot)
	if !ready {
		return errors.New("请先完成本机 Tailnet 授权。")
	}
	return m.bindPeer(device, scope, knownPeer(snapshot, node), false)
}

// Use the same snapshot that resolved the node or invitation address.
func (m *Manager) bindPeer(device string, scope nodeScope, peer *ipnstate.PeerStatus, invited bool) error {
	previous := m.bindings[device]
	if previous.Route != nil || previous.Preference != nil {
		return errors.New("请先将该设备切回原生通道，再修改绑定。")
	}
	if peer == nil || peer.ID == "" || string(peer.ID) == scope.Self {
		return errors.New("请选择当前 Tailnet 中可见的对端节点。")
	}
	node := string(peer.ID)
	for id, entry := range m.bindings {
		if id != device && entry.Scope == scope && entry.Node == node {
			return errors.New("该 Tailnet 节点已绑定其他设备。")
		}
	}
	entry := binding{Scope: scope, Node: node, Name: peerName(peer), Auto: invited, InvitePending: invited}
	if err := m.saveBinding(device, &entry); err != nil {
		return err
	}
	if previous.Scope != scope || previous.Node != node {
		m.closeDeviceBridge(device)
	}
	return m.setIdentityBlocked(device, false)
}

func (m *Manager) Forget(device string) error {
	if err := m.forgetBinding(device); err != nil {
		return err
	}
	return m.setIdentityBlocked(device, false)
}

func (m *Manager) forgetBinding(device string) error {
	if _, found := m.bindings[device]; !found {
		return m.bindingError
	}
	// Even if persisting the removal fails, revoke any live bridge session.
	m.closeDeviceBridge(device)
	if err := m.saveBinding(device, nil); err != nil {
		return err
	}
	if len(m.bindings) == 0 {
		m.closeInbound()
	}
	return nil
}
