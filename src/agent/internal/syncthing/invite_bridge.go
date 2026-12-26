package syncthing

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	bridgeLife          = 2*time.Hour + 2*time.Minute
	bridgePeers         = 16
	bridgeOffers        = 32
	bridgeCandidateLife = 3 * time.Minute
	bridgePending       = 64
)

var (
	errBridgeClosed  = errors.New("邀请通道已关闭，请重新连接。")
	errBridgeLimit   = errors.New("邀请通道正忙，请稍后重试。")
	errBridgeInvalid = errors.New("邀请通道参数无效。")
)

// InviteBridge owns one disposable Syncthing instance. Its candidates are
// never trusted by the user's manager. Only the invitation protocol can
// establish a grant. No peer-provided folder or path is ever accepted here.
type InviteBridge struct {
	mu        sync.Mutex
	engine    *Manager
	id        string
	addresses []string
	done      chan struct{}
	changed   <-chan struct{}
	timer     *time.Timer
	expires   time.Time
	isolated  string // test fixture's loopback listener, never taken from a link
	peers     map[string]time.Time
	sent      map[string]InviteOffer
}

// NewInviteBridge must run under the parent's manager gate. The returned
// instance is independent and serializes its own calls. ctx bounds startup.
func (m *Manager) NewInviteBridge(ctx context.Context) (*InviteBridge, error) {
	if err := m.Health(ctx); err != nil {
		return nil, err
	}
	var main networkOptions
	if err := m.rest(ctx, "GET", "config/options", nil, &main); err != nil {
		return nil, err
	}
	if !m.nativeSync {
		return nil, errBridgeInvalid
	}
	listen, err := bridgeListeners(main)
	if err != nil {
		return nil, err
	}
	main.ListenAddresses = listen
	return m.startInviteBridge(ctx, main, "")
}

// Preserve disabled transports and local bind restrictions. Syncthing
// advertises the actual ephemeral port chosen by the OS for :0 listeners.
func bridgeListeners(main networkOptions) ([]string, error) {
	for _, server := range main.GlobalAnnounceServers {
		if main.GlobalAnnounceEnabled && server != "default" && !validServer("discovery", server) {
			return nil, errNetworkUnknown
		}
	}
	var listen []string
	for _, address := range main.ListenAddresses {
		if isRelayListener(address) {
			if !main.RelaysEnabled {
				continue
			}
			if address != publicRelayPool && !validServer("relay", address) {
				return nil, errNetworkUnknown
			}
			listen = append(listen, address)
			continue
		}
		u, err := url.Parse(address)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Path != "" || u.Fragment != "" || u.Host == "" ||
			(u.Scheme != "tcp" && u.Scheme != "quic") || u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil {
			return nil, errNetworkUnknown
		}
		listen = append(listen, u.Scheme+"://"+net.JoinHostPort(u.Hostname(), "0"))
	}
	if len(listen) == 0 {
		return nil, errNetworkUnknown
	}
	return listen, nil
}

func (m *Manager) startInviteBridge(ctx context.Context, network networkOptions, isolated string) (*InviteBridge, error) {
	root, err := os.MkdirTemp(m.root, ".invite-")
	if err != nil {
		return nil, errors.New("无法建立独立邀请目录。")
	}
	child, err := New(m.binary, root, m.app, m.expected)
	if err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			child.Close()
			_ = os.RemoveAll(root)
		}
	}()
	// The child starts local-only. Never call prepareNetwork, Snapshot or
	// Action on it, as they apply the ordinary engine's network defaults.
	child.nativeSync = false
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := child.Start(ctx); err != nil {
		return nil, err
	}
	for {
		state, _ := child.status(ctx)
		if state == "ready" {
			break
		}
		if state != "starting" {
			return nil, errUnavailable
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	if err := child.rest(ctx, "PATCH", "config/devices/"+child.device, map[string]string{"name": "SyncCat"}, nil); err != nil {
		return nil, err
	}
	options := map[string]any{
		"listenAddresses": network.ListenAddresses, "relaysEnabled": network.RelaysEnabled,
		"globalAnnounceEnabled": network.GlobalAnnounceEnabled, "localAnnounceEnabled": network.LocalAnnounceEnabled,
		"reconnectionIntervalS": 2, "natEnabled": false, "urAccepted": -1, "startBrowser": false,
		"crashReportingEnabled": false, "autoUpgradeIntervalH": 0, "connectionLimitMax": bridgePeers,
		"maxSendKbps": 256, "maxRecvKbps": 256, "limitBandwidthInLan": true,
	}
	if network.GlobalAnnounceEnabled {
		options["globalAnnounceServers"] = network.GlobalAnnounceServers
	}
	if err := child.rest(ctx, "PATCH", "config/options", options, nil); err != nil {
		return nil, err
	}
	// This generation belongs to the manager gate. Closing its channel
	// invalidates all outstanding invitations without waiting for a worker.
	if m.inviteNetworkChanged == nil {
		m.inviteNetworkChanged = make(chan struct{})
	}
	b := &InviteBridge{
		engine: child, id: child.device, done: make(chan struct{}), isolated: isolated,
		changed: m.inviteNetworkChanged,
		peers:   make(map[string]time.Time), sent: make(map[string]InviteOffer), expires: time.Now().Add(bridgeLife),
	}
	// The same explicitly configured private relay is usable by address
	// even without any public discovery. Never import a link-supplied URL.
	if !strings.HasPrefix(isolated, "relay://") {
		b.addresses = []string{"dynamic"}
	}
	for _, address := range network.ListenAddresses {
		if strings.HasPrefix(address, "relay://") {
			b.addresses = append(b.addresses, address)
		}
	}
	ready = true
	b.timer = time.AfterFunc(bridgeLife, b.expire)
	go func() {
		select {
		case <-child.Done():
		case <-b.changed:
		}
		b.Close()
	}()
	return b, nil
}

func (b *InviteBridge) ID() string            { return b.id }
func (b *InviteBridge) Done() <-chan struct{} { return b.done }

// Retired also covers the time between a network change and process exit.
func (b *InviteBridge) Retired() bool {
	select {
	case <-b.changed:
		return true
	case <-b.done:
		return true
	default:
		return false
	}
}

func (b *InviteBridge) expire() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.engine != nil && !time.Now().Before(b.expires) {
		b.closeLocked()
	}
}

func (b *InviteBridge) active() error {
	if b.engine == nil || b.Retired() || !time.Now().Before(b.expires) {
		return errBridgeClosed
	}
	select {
	case <-b.engine.Done():
		return errBridgeClosed
	default:
		return nil
	}
}

// Renew keeps the same isolated identity for a newly created invitation.
func (b *InviteBridge) Renew() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return err
	}
	b.expires = time.Now().Add(bridgeLife)
	b.timer.Reset(bridgeLife)
	return nil
}

func (b *InviteBridge) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked()
}

func (b *InviteBridge) closeLocked() {
	if b.engine == nil {
		return
	}
	b.timer.Stop()
	b.engine.Close()
	_ = os.RemoveAll(b.engine.root)
	b.engine = nil
	b.peers = nil
	b.sent = nil
	close(b.done)
}

func (b *InviteBridge) Connect(ctx context.Context, peer string) error {
	return b.ConnectAt(ctx, peer, nil)
}

// Explicit addresses are allowed only in the opt-in loopback fixture.
// Production connections use the engine's own discovery configuration.
func (b *InviteBridge) ConnectAt(ctx context.Context, peer string, addresses []string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return err
	}
	if len(addresses) != 0 {
		if b.isolated == "" || len(addresses) != 1 {
			return errBridgeInvalid
		}
		if strings.HasPrefix(b.isolated, "relay://") {
			if addresses[0] != b.isolated {
				return errBridgeInvalid
			}
		} else if !bridgeLoopback(addresses[0], "tcp") {
			return errBridgeInvalid
		}
	}
	if err := b.dropExpired(ctx); err != nil {
		return err
	}
	return b.connect(ctx, peer, addresses)
}

func bridgeLoopback(address, scheme string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != scheme || u.Hostname() != "127.0.0.1" || u.User != nil || u.Fragment != "" {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || u.Host != net.JoinHostPort("127.0.0.1", u.Port()) {
		return false
	}
	if scheme == "tcp" {
		return address == "tcp://"+u.Host
	}
	id, err := normalizeDeviceID(u.Query().Get("id"))
	return err == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "id="+id
}

func (b *InviteBridge) connect(ctx context.Context, peer string, addresses []string) error {
	id, err := b.engine.peerID(peer)
	if err != nil || id != peer {
		return errBridgeInvalid
	}
	if _, ok := b.peers[peer]; ok {
		b.peers[peer] = time.Now().Add(bridgeCandidateLife)
		return nil
	}
	if len(b.peers) >= bridgePeers {
		return errBridgeLimit
	}
	if len(addresses) == 0 {
		addresses = b.addresses
	}
	cfg := map[string]any{"deviceID": peer, "addresses": addresses, "name": "SyncCat", "autoAcceptFolders": false, "introducer": false, "paused": false}
	if err := b.engine.rest(ctx, "POST", "config/devices", cfg, nil); err != nil {
		if errors.Is(err, errRejected) {
			return err
		}
		// Cancellation may race the engine committing this request. Never
		// leave an unaccounted peer behind if the write outcome is unknown.
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if b.engine.rest(cleanup, "DELETE", "config/devices/"+peer, nil, nil) != nil {
			b.closeLocked()
		}
		return err
	}
	b.peers[peer] = time.Now().Add(bridgeCandidateLife)
	return nil
}

// Forget removes only the isolated relationship, including our offers to it.
func (b *InviteBridge) Forget(ctx context.Context, peer string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return err
	}
	return b.forget(ctx, peer)
}

func (b *InviteBridge) forget(ctx context.Context, peer string) error {
	if _, ok := b.peers[peer]; !ok {
		return nil
	}
	for id, offer := range b.sent {
		if offer.Peer == peer {
			if err := b.withdraw(ctx, id); err != nil {
				return err
			}
		}
	}
	if err := b.engine.rest(ctx, "DELETE", "config/devices/"+peer, nil, nil); err != nil {
		return err
	}
	delete(b.peers, peer)
	return nil
}

func (b *InviteBridge) dropExpired(ctx context.Context) error {
	now := time.Now()
	for peer, until := range b.peers {
		if !until.After(now) {
			if err := b.forget(ctx, peer); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *InviteBridge) admit(ctx context.Context) error {
	now := time.Now()
	var pending map[string]struct{ Time time.Time }
	if err := b.engine.rest(ctx, "GET", "cluster/pending/devices", nil, &pending); err != nil {
		return err
	}
	ids := make([]string, 0, len(pending))
	for peer, candidate := range pending {
		if _, ok := b.peers[peer]; !ok && !candidate.Time.IsZero() {
			ids = append(ids, peer)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return pending[b].Time.Compare(pending[a].Time) })
	// Keep recent candidates eligible without retaining an ever-growing
	// queue of stale requests. Limit maintenance writes on each poll.
	n := min(len(ids), bridgePending)
	for n > 0 && now.Sub(pending[ids[n-1]].Time) > bridgeCandidateLife {
		n--
	}
	for _, peer := range ids[n:min(len(ids), n+4)] {
		if err := b.engine.rest(ctx, "DELETE", "cluster/pending/devices?device="+url.QueryEscape(peer), nil, nil); err != nil {
			return err
		}
	}
	// Leave room for explicit outgoing requests even if many strangers
	// have seen the temporary device ID.
	slots := max(0, bridgePeers-2-len(b.peers))
	for _, peer := range ids[:min(n, 4, slots)] {
		if err := b.connect(ctx, peer, nil); err != nil {
			return err
		}
	}
	return nil
}
