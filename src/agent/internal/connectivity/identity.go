package connectivity

import (
	"context"
	"crypto/tls"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

type identityNetwork interface {
	IdentityNetwork(context.Context) (*tailnet.IdentityNetwork, error)
	IdentityTarget(*tailnet.IdentityNetwork, string) (string, bool)
	BindIdentity(context.Context, *tailnet.IdentityNetwork, string, netip.Addr) (bool, error)
}

type identities struct {
	engine  *syncthing.Manager
	network identityNetwork
	gate    chan struct{}
}

type identityRound struct {
	view       *tailnet.IdentityNetwork
	engineDone <-chan struct{}
	cert       tls.Certificate
	name       string
	paired     map[string]string
}

// The management gate is never held across a peer dial, accept, or TLS read.
func (m identities) local(ctx context.Context, op func() error) error {
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
		if err := ctx.Err(); err != nil {
			return err
		}
		return op()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m identities) snapshot(ctx context.Context, previous *identityRound) *identityRound {
	var current *identityRound
	_ = m.local(ctx, func() error {
		view, err := m.network.IdentityNetwork(ctx)
		if err != nil || view == nil || len(view.Peers) == 0 {
			return err
		}
		name, devices, err := m.engine.IdentityProfile(ctx)
		if err != nil {
			return err
		}
		paired := make(map[string]string)
		for _, device := range devices {
			if target, ok := m.network.IdentityTarget(view, device.ID); ok && !device.Paused {
				paired[device.ID] = target
			}
		}
		if len(paired) == 0 {
			return nil
		}
		done := m.engine.Done()
		var cert tls.Certificate
		if previous != nil && previous.engineDone == done {
			cert = previous.cert
		} else {
			cert, err = m.engine.IdentityCertificate()
			if err != nil {
				return err
			}
		}
		current = &identityRound{view: view, engineDone: done, cert: cert, paired: paired, name: name}
		return nil
	})
	return current
}

func (m identities) exchange(ctx context.Context, round *identityRound, raw net.Conn, incoming bool, addr netip.Addr, node string) error {
	session := identitySession{cert: round.cert, paired: round.paired,
		proof: identityProof{Node: round.view.Self, Target: node, Network: round.view.Tailnet}}
	return session.exchange(ctx, raw, incoming, func(device string) (deviceProfile, error) {
		var profile deviceProfile
		err := m.local(ctx, func() error {
			// The peer may have been removed, paused or unbound during TLS.
			name, devices, err := m.engine.IdentityProfile(ctx)
			if err != nil || round.engineDone != m.engine.Done() || !slices.ContainsFunc(devices, func(d syncthing.Device) bool {
				return d.ID == device && !d.Paused
			}) {
				return errIdentity
			}
			profile.Name = name
			if !profile.valid() {
				return errIdentity
			}
			_, err = m.network.BindIdentity(ctx, round.view, device, addr)
			return err
		})
		return profile, err
	}, func(device string, profile deviceProfile) error {
		return m.local(ctx, func() error {
			if target, ok := m.network.IdentityTarget(round.view, device); !ok || target != node || round.engineDone != m.engine.Done() {
				return errIdentity
			}
			if _, err := m.network.BindIdentity(ctx, round.view, device, addr); err != nil {
				return err
			}
			return m.engine.ApplyReportedName(ctx, device, profile.Name)
		})
	})
}

const (
	identityInterval  = 8 * time.Second
	identityHeartbeat = 2 * time.Minute
	identityRetry     = 45 * time.Second
	identityBatch     = 3
)

type identitySchedule struct {
	next map[string]time.Time
	last *identityRound
}

func (s *identitySchedule) due(now time.Time, round *identityRound) []tailnet.IdentityPeer {
	if s.last == nil || !s.last.view.SameNode(round.view) {
		s.next = make(map[string]time.Time)
	}
	changed := s.last == nil || s.last.name != round.name
	paired := s.last == nil || !maps.Equal(s.last.paired, round.paired)
	s.last = round
	nodes := make(map[string]bool)
	for _, target := range round.paired {
		nodes[target] = true
	}
	var due []tailnet.IdentityPeer
	visible := make(map[string]bool)
	for _, peer := range round.view.Peers {
		known := nodes[peer.Node]
		// Unbound candidates must be visible SyncCat app nodes. A name
		// is only a discovery hint; both credentials are checked separately.
		if !peer.Online || len(peer.Addresses) == 0 || !(known || nodes[""] && peer.IsSyncCat) {
			continue
		}
		visible[peer.Node] = true
		if (changed && known) || (paired && !known) {
			delete(s.next, peer.Node)
		}
		if !s.next[peer.Node].After(now) {
			due = append(due, peer)
		}
	}
	maps.DeleteFunc(s.next, func(id string, _ time.Time) bool { return !visible[id] })
	slices.SortStableFunc(due, func(a, b tailnet.IdentityPeer) int { return s.next[a.Node].Compare(s.next[b.Node]) })
	due = due[:min(len(due), identityBatch)]
	for _, peer := range due {
		interval := identityRetry
		if nodes[peer.Node] {
			interval = identityHeartbeat
		}
		s.next[peer.Node] = now.Add(interval)
	}
	return due
}

// A listener belongs to one tsnet generation. Even an in-flight accept must
// use the current pairing list and may not cross a network or login change.
func (m identities) acceptIdentities(ctx context.Context, listener net.Listener, network *tailnet.IdentityNetwork,
	active *atomic.Pointer[identityRound], workers *sync.WaitGroup, slots chan struct{}, stopped chan struct{}) {
	defer close(stopped)
	for {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		round := active.Load()
		if round == nil || !round.view.SameNode(network) {
			_ = raw.Close()
			continue
		}
		remote, err := netip.ParseAddrPort(raw.RemoteAddr().String())
		ip := remote.Addr().Unmap()
		node := round.view.NodeForIP(ip)
		if err != nil || node == "" {
			_ = raw.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			workers.Go(func() {
				defer func() { <-slots }()
				session, done := context.WithTimeout(ctx, identityTimeout)
				defer done()
				_ = m.exchange(session, round, raw, true, ip, node)
			})
		default:
			_ = raw.Close()
		}
	}
}

// MaintainIdentities is shared by the desktop sidecar and server, independent
// of any UI or file transfer. Each exchange is limited to one device profile.
func MaintainIdentities(ctx context.Context, engine *syncthing.Manager, network *tailnet.Manager, gate chan struct{}) {
	m := identities{engine, network, gate}
	var active atomic.Pointer[identityRound]
	var schedule identitySchedule
	var listener net.Listener
	var stopped chan struct{}
	var workers sync.WaitGroup
	slots := make(chan struct{}, 4)
	closeListener := func() {
		if listener != nil {
			_ = listener.Close()
			<-stopped
			listener = nil
		}
	}
	defer func() { closeListener(); workers.Wait() }()
	ticker := time.NewTicker(identityInterval)
	defer ticker.Stop()
	for {
		poll, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		round := m.snapshot(poll, schedule.last)
		cancel()
		prior := active.Swap(round)
		if round == nil || prior == nil || !round.view.SameNode(prior.view) {
			closeListener()
			schedule = identitySchedule{}
		}
		if round != nil {
			select {
			case <-stopped:
				closeListener()
			default:
			}
			if listener == nil {
				if l, err := round.view.Listen(); err == nil {
					listener = l
					stopped = make(chan struct{})
					go m.acceptIdentities(ctx, l, round.view, &active, &workers, slots, stopped)
				}
			}
			for _, peer := range schedule.due(time.Now(), round) {
				workers.Go(func() {
					session, done := context.WithTimeout(ctx, identityTimeout)
					defer done()
					ip := peer.Addresses[0]
					raw, err := round.view.Dial(session, ip)
					if err != nil {
						return
					}
					_ = m.exchange(session, round, raw, false, ip, peer.Node)
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
