package tailnet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

const syncPort = "22000"

type liveSession struct {
	device        string
	engineAddress string
	peer          net.Conn
	scope         nodeScope
	node          string
}

type bridgePolicy struct {
	mu       sync.Mutex
	engine   string
	allowed  map[string]binding
	sessions map[net.Conn]liveSession
	onChange func(time.Time, string, bool)
}

func newBridgePolicy() *bridgePolicy {
	return &bridgePolicy{sessions: make(map[net.Conn]liveSession)}
}

func (m *Manager) ObserveBridgeChanges(change func(time.Time, string, bool)) {
	m.bridgePolicy.mu.Lock()
	m.bridgePolicy.onChange = change
	m.bridgePolicy.mu.Unlock()
}

func (p *bridgePolicy) update(engine string, allowed map[string]binding) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for connection, session := range p.sessions {
		old, current := p.allowed[session.device], allowed[session.device]
		if engine != p.engine || old.Scope != current.Scope || old.Node != current.Node {
			_ = connection.Close()
			_ = session.peer.Close()
		}
	}
	p.engine, p.allowed = engine, allowed
}

func (p *bridgePolicy) inbound(scope nodeScope, node string) (device, engine string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, entry := range p.allowed {
		if entry.Scope == scope && entry.Node == node {
			return id, p.engine
		}
	}
	return "", ""
}

func (p *bridgePolicy) track(connection net.Conn, session liveSession) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, allowed := p.allowed[session.device]
	if !allowed || entry.Scope != session.scope || entry.Node != session.node {
		return false
	}
	p.sessions[connection] = session
	if p.onChange != nil {
		p.onChange(time.Now(), session.device, true)
	}
	return true
}

func (p *bridgePolicy) untrack(connection net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if session, found := p.sessions[connection]; found {
		delete(p.sessions, connection)
		if p.onChange != nil {
			p.onChange(time.Now(), session.device, false)
		}
	}
}

func (p *bridgePolicy) closeDevice(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for connection, session := range p.sessions {
		if session.device == id {
			_ = connection.Close()
			_ = session.peer.Close()
		}
	}
	delete(p.allowed, id)
}

func (m *Manager) HasBridgeSession(device, address string) bool {
	p := m.bridgePolicy
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, session := range p.sessions {
		if session.device == device && session.engineAddress == address {
			return true
		}
	}
	return false
}

type relayListener struct {
	net.Listener
	cancel context.CancelFunc
}

func (r *relayListener) stop() {
	r.cancel()
	_ = r.Close()
}

func (m *Manager) startRelay(listener net.Listener, connect func(context.Context, net.Conn) (liveSession, error)) *relayListener {
	ctx, cancel := context.WithCancel(context.Background())
	result := &relayListener{Listener: listener, cancel: cancel}
	policy := m.bridgePolicy
	pending := make(chan struct{}, 16)
	go func() {
		for {
			incoming, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case pending <- struct{}{}:
			default:
				_ = incoming.Close()
				continue
			}
			go func() {
				defer incoming.Close()
				setup, done := context.WithTimeout(ctx, 7*time.Second)
				session, err := connect(setup, incoming)
				done()
				<-pending
				if err != nil {
					return
				}
				defer session.peer.Close()
				if !policy.track(incoming, session) {
					return
				}
				defer policy.untrack(incoming)
				stop := context.AfterFunc(ctx, func() {
					_ = incoming.Close()
					_ = session.peer.Close()
				})
				defer stop()
				relayTCP(incoming, session.peer)
			}()
		}
	}()
	return result
}

func relayTCP(a, b net.Conn) {
	pump := func(dst, src net.Conn) {
		if _, err := io.Copy(dst, src); err != nil {
			_ = dst.Close()
			_ = src.Close()
			return
		}
		if half, ok := dst.(interface{ CloseWrite() error }); ok {
			if half.CloseWrite() == nil {
				return
			}
		}
		_ = dst.Close()
	}
	var pending sync.WaitGroup
	pending.Go(func() { pump(a, b) })
	pump(b, a)
	pending.Wait()
}

// RefreshBridge restricts the listener to still-paired devices on the current Tailnet.
func (m *Manager) RefreshBridge(ctx context.Context, engine string, paired []string) error {
	if m.server == nil || engine == "" || len(m.bindings) == 0 {
		m.bridgePolicy.update("", nil)
		m.closeInbound()
		return nil
	}
	client := m.client
	status, err := client.StatusWithoutPeers(ctx)
	if err != nil {
		return errors.New("无法确认当前 Tailnet 节点。")
	}
	scope, ready := scopeOf(status)
	allowed := make(map[string]binding, len(m.bindings))
	if ready {
		for _, device := range paired {
			if entry, found := m.activeBinding(device); found && entry.Scope == scope {
				allowed[device] = entry
			}
		}
	}
	m.bridgePolicy.update(engine, allowed)
	if len(allowed) == 0 {
		m.closeInbound()
		return nil
	}
	if m.inbound != nil {
		return nil
	}
	listener, err := m.server.Listen("tcp", ":"+syncPort)
	if err != nil {
		return errors.New("无法启用本机 Tailnet 同步入口。")
	}
	policy := m.bridgePolicy
	m.inbound = m.startRelay(listener, func(ctx context.Context, remote net.Conn) (liveSession, error) {
		identity, err := client.WhoIs(ctx, remote.RemoteAddr().String())
		if err != nil || identity == nil || identity.Node == nil || identity.Node.StableID == "" {
			return liveSession{}, errors.New("unrecognized Tailnet origin")
		}
		current, err := client.StatusWithoutPeers(ctx)
		if err != nil {
			return liveSession{}, err
		}
		scope, ready := scopeOf(current)
		device, destination := policy.inbound(scope, string(identity.Node.StableID))
		if !ready || destination == "" {
			return liveSession{}, errors.New("unbound Tailnet origin")
		}
		engineConn, err := (&net.Dialer{}).DialContext(ctx, "tcp", destination)
		if err != nil {
			return liveSession{}, err
		}
		return liveSession{device: device, engineAddress: engineConn.LocalAddr().String(), peer: engineConn, scope: scope, node: string(identity.Node.StableID)}, nil
	})
	return nil
}

func (m *Manager) openOutgoing(ctx context.Context, device, preferred string) (string, error) {
	if m.server == nil {
		return "", errors.New("请先完成本机 Tailnet 授权。")
	}
	entry, found := m.activeBinding(device)
	snapshot, err := m.peerStatus(ctx)
	if err != nil {
		return "", err
	}
	scope, ready := scopeOf(snapshot)
	if !found || !ready || entry.Scope != scope {
		return "", errors.New("请在当前 Tailnet 中绑定该设备。")
	}
	if current := m.outbound[device]; current != nil {
		return current.Addr().String(), nil
	}
	bind := "127.0.0.1:0"
	if addr, err := netip.ParseAddrPort(preferred); err == nil && addr.Addr() == netip.MustParseAddr("127.0.0.1") {
		bind = preferred
	}
	listener, err := net.Listen("tcp4", bind)
	if err != nil && bind != "127.0.0.1:0" {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		return "", errors.New("无法分配本机 Tailnet 转发端口。")
	}
	server, client := m.server, m.client
	m.outbound[device] = m.startRelay(listener, func(ctx context.Context, engineConn net.Conn) (liveSession, error) {
		status, err := client.Status(ctx)
		if err != nil {
			return liveSession{}, err
		}
		current, ready := scopeOf(status)
		if !ready || current != entry.Scope {
			return liveSession{}, errors.New("Tailnet identity changed")
		}
		peer := knownPeer(status, entry.Node)
		if peer == nil {
			return liveSession{}, errors.New("bound Tailnet node unavailable")
		}
		destination := net.JoinHostPort(peer.TailscaleIPs[0].String(), syncPort)
		remote, err := server.Dial(ctx, "tcp", destination)
		if err != nil {
			return liveSession{}, err
		}
		return liveSession{device: device, engineAddress: engineConn.LocalAddr().String(), peer: remote, scope: current, node: entry.Node}, nil
	})
	return listener.Addr().String(), nil
}

func (m *Manager) closeOutgoing(device string) {
	if current := m.outbound[device]; current != nil {
		current.stop()
		delete(m.outbound, device)
	}
}

func (m *Manager) closeDeviceBridge(device string) {
	m.closeOutgoing(device)
	m.bridgePolicy.closeDevice(device)
}

func (m *Manager) closeInbound() {
	if m.inbound != nil {
		m.inbound.stop()
		m.inbound = nil
	}
}
