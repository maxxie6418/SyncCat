package shareinvite

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

var (
	errSessionUnavailable = errors.New("设备请求不可用，请检查两端的内嵌 Tailnet、版本和连接。仍可使用普通邀请链接。")
	errSessionInvalid     = errors.New("设备身份、授权或网络路径已变化，请刷新后重新发起。")
	errSessionBusy        = errors.New("已有同类请求或本机正在测速，请稍后重试。")
	errSessionConsent     = errors.New("请确认本次设备授权和允许的范围。")
	errSessionLAN         = errors.New("当前无法核实两端的物理局域网 TCP 连接，请检查实际通道。")
)

// Only the native bridge supplies a desktop path. ProbePath is a route name,
// never a path on the local filesystem.
type PeerFields struct {
	Node      string `json:"node,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Pair      bool   `json:"pair,omitempty"`
	Share     bool   `json:"share,omitempty"`
	Consent   bool   `json:"consent,omitempty"`
	ProbePath string `json:"path,omitempty"`
	probeLimits
}

type probeLimits struct {
	Direction string `json:"direction,omitempty"`
	MaxMiB    int    `json:"maxMiB,omitempty"`
	Seconds   int    `json:"seconds,omitempty"`
}

func (p probeLimits) within(offer probeLimits) bool {
	return (p.Direction == "both" || p.Direction == "upload" || p.Direction == "download") &&
		(offer.Direction == "both" || p.Direction == offer.Direction) &&
		p.MaxMiB > 0 && p.MaxMiB <= offer.MaxMiB && p.Seconds > 0 && p.Seconds <= offer.Seconds
}

type sessionOffer struct {
	SessionID string    `json:"sessionId"`
	Kind      string    `json:"kind"`
	Expires   time.Time `json:"expiresAt"`
	FolderID  string    `json:"folderId,omitempty"`
	Label     string    `json:"label,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	Path      string    `json:"path,omitempty"`
	probeLimits
}

type peerItem struct {
	sessionOffer
	DeviceID string                    `json:"deviceId"`
	Name     string                    `json:"name"`
	Incoming bool                      `json:"incoming"`
	State    string                    `json:"state"`
	Message  string                    `json:"message,omitempty"`
	Report   *connectivity.ProbeReport `json:"report,omitempty"`
}

type peerTarget struct {
	Node string `json:"node"`
	Name string `json:"name"`
}

type peerStatus struct {
	Available bool         `json:"available"`
	Targets   []peerTarget `json:"targets"`
	Sessions  []peerItem   `json:"sessions"`
}

// The transport uses immutable views outside the manager gate. All callbacks
// into the mutable network manager below run under Service.Local.
type peerNetwork struct {
	view    func(context.Context) (*tailnet.IdentityNetwork, error)
	targets func(context.Context) ([]peerTarget, error)
	bound   func(*tailnet.IdentityNetwork, string) (string, bool)
	verify  func(context.Context, *tailnet.IdentityNetwork, string, string, netip.Addr, bool) bool
	lan     func(context.Context, *syncthing.Manager, string) (netip.Addr, netip.Addr, bool)
	listen  func(*tailnet.IdentityNetwork) (net.Listener, error)
	dial    func(*tailnet.IdentityNetwork, context.Context, string) (net.Conn, error)
}

func (s *Service) StartPeers(ctx context.Context, m *tailnet.Manager) {
	s.startPeers(ctx, peerNetwork{
		view: m.IdentityNetwork, bound: m.IdentityTarget, verify: m.VerifySession, lan: m.SessionLAN,
		listen: (*tailnet.IdentityNetwork).ListenSessions, dial: (*tailnet.IdentityNetwork).DialSession,
		targets: func(ctx context.Context) ([]peerTarget, error) {
			list, err := m.OwnedTargets(ctx)
			targets := make([]peerTarget, 0, len(list))
			for _, t := range list {
				targets = append(targets, peerTarget{t.Node(), t.Name()})
			}
			return targets, err
		},
	})
	m.OnSessionRevoked(s.peers.revoke)
}

func (h *peerHub) revoke(device string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.items {
		if activeState(p.item.State) && (device == "" || p.peer == device) {
			p.finishLocked("failed", errSessionInvalid.Error(), nil)
		}
	}
	if device == "" {
		h.listening = nil
		clear(h.items)
	}
}

type peerHub struct {
	*Service
	net       peerNetwork
	ctx       context.Context
	stop      context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex // never held while acquiring the manager gate or performing I/O
	listening *tailnet.IdentityNetwork
	items     map[string]*session
}

type session struct {
	hub                     *peerHub
	ctx                     context.Context
	cancel                  context.CancelFunc
	conn                    *tls.Conn
	view                    *tailnet.IdentityNetwork
	self, node, peer        string
	cert                    tls.Certificate
	ip, localLAN, remoteLAN netip.Addr
	incoming                bool
	offer                   sessionOffer
	decision                chan Request
	item                    peerItem // guarded by hub.mu
}

func (s *Service) startPeers(ctx context.Context, transport peerNetwork) {
	ctx, stop := context.WithCancel(ctx)
	h := &peerHub{Service: s, net: transport, ctx: ctx, stop: stop, items: make(map[string]*session)}
	s.peers = h
	h.wg.Go(h.serve)
}

func (h *peerHub) close() {
	h.mu.Lock()
	h.stop()
	h.mu.Unlock()
	h.wg.Wait()
}

func (s *Service) DecoratePeers(snapshot *syncthing.Snapshot) {
	h := s.peers
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	snapshot.PeerSessions = h.listening != nil
	for _, p := range h.items {
		if p.incoming && p.item.State == "waiting" && p.offer.Expires.After(s.now()) {
			snapshot.PeerRequests++
		}
	}
}

func (h *peerHub) snapshot(ctx context.Context) (*tailnet.IdentityNetwork, error) {
	var view *tailnet.IdentityNetwork
	err := h.Local(ctx, func() error {
		var err error
		view, err = h.net.view(ctx)
		return err
	})
	return view, err
}

func (h *peerHub) serve() {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	var active *tailnet.IdentityNetwork
	var listener net.Listener
	var ended chan struct{}
	reset := func() {
		h.mu.Lock()
		h.listening = nil
		for _, p := range h.items {
			if activeState(p.item.State) {
				p.cancel()
			}
		}
		clear(h.items)
		h.mu.Unlock()
		if listener != nil {
			_ = listener.Close()
		}
		listener, active, ended = nil, nil, nil
	}
	defer reset()
	for h.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(h.ctx, 3*time.Second)
		view, err := h.snapshot(ctx)
		cancel()
		if err == nil && !active.SameNode(view) {
			reset()
			if view != nil {
				ln, e := h.net.listen(view)
				if e == nil && ln != nil {
					active, listener, ended = view, ln, make(chan struct{})
					h.mu.Lock()
					h.listening = view
					h.mu.Unlock()
					done := ended
					h.wg.Go(func() { defer close(done); h.accept(ln, view) })
				}
			}
		}
		select {
		case <-h.ctx.Done():
			return
		case <-ended:
			reset()
			select {
			case <-h.ctx.Done():
				return
			case <-tick.C:
			}
		case <-tick.C:
		}
	}
}

func (h *peerHub) accept(listener net.Listener, epoch *tailnet.IdentityNetwork) {
	slots := make(chan struct{}, 8)
	for {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			h.wg.Go(func() {
				defer func() { <-slots }()
				ctx, cancel := context.WithTimeout(h.ctx, 8*time.Second)
				defer cancel()
				view, e := h.snapshot(ctx)
				if e != nil || !epoch.SameNode(view) {
					raw.Close()
					return
				}
				if _, e = h.open(ctx, raw, view, Request{}); e != nil {
					raw.Close()
				}
			})
		default:
			raw.Close()
		}
	}
}

func activeState(state string) bool { return state == "waiting" || state == "running" }

func (h *peerHub) register(p *session, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil || !p.view.SameNode(h.listening) {
		return errSessionUnavailable
	}
	active := 0
	var oldest *session
	for _, q := range h.items {
		if q.offer.SessionID == p.offer.SessionID {
			return errSessionBusy
		}
		if activeState(q.item.State) {
			active++
			if q.offer.Kind == p.offer.Kind && (p.offer.Kind == "probe" || p.peer == q.peer) {
				return errSessionBusy
			}
		} else if oldest == nil || q.offer.Expires.Before(oldest.offer.Expires) {
			oldest = q
		}
	}
	if active >= 8 {
		return errSessionBusy
	}
	if len(h.items) >= 32 && oldest != nil {
		delete(h.items, oldest.offer.SessionID)
	}
	p.item = peerItem{sessionOffer: p.offer, DeviceID: p.peer, Name: name, Incoming: p.incoming, State: "waiting"}
	h.items[p.offer.SessionID] = p
	return nil
}

func (p *session) current() peerItem {
	p.hub.mu.Lock()
	defer p.hub.mu.Unlock()
	return p.item
}

func (p *session) finish(state, message string, report *connectivity.ProbeReport) peerItem {
	p.hub.mu.Lock()
	defer p.hub.mu.Unlock()
	return p.finishLocked(state, message, report)
}

func (p *session) finishLocked(state, message string, report *connectivity.ProbeReport) peerItem {
	if activeState(p.item.State) {
		p.item.State, p.item.Message, p.item.Report = state, message, report
		p.cancel()
		// Keep bounded result rows only. Never retain the socket, session
		// certificate, login snapshot, selection or remote folder name.
		p.item.FolderID, p.item.Label, p.item.Mode, p.item.Name = "", "", "", ""
		if state != "complete" {
			p.item.DeviceID = ""
		}
		if p.hub.items[p.offer.SessionID] == p {
			p.hub.items[p.offer.SessionID] = &session{item: p.item, offer: p.item.sessionOffer}
		}
	}
	return p.item
}

func (h *peerHub) status(ctx context.Context) (peerStatus, error) {
	out := peerStatus{Targets: []peerTarget{}, Sessions: []peerItem{}}
	view, err := h.snapshot(ctx)
	if err != nil {
		return out, errSessionUnavailable
	}
	h.mu.Lock()
	out.Available = view.SameNode(h.listening)
	var pending []*session
	if out.Available {
		for _, p := range h.items {
			if activeState(p.item.State) {
				pending = append(pending, p)
			} else {
				out.Sessions = append(out.Sessions, p.item)
			}
		}
	}
	h.mu.Unlock()
	if !out.Available {
		return out, nil
	}
	err = h.Local(ctx, func() error {
		targets, e := h.net.targets(ctx)
		if e == nil {
			out.Targets = append(out.Targets, targets...)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, p := range pending {
		if p.check(ctx) != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			out.Sessions = append(out.Sessions, p.finish("failed", errSessionInvalid.Error(), nil))
			continue
		}
		out.Sessions = append(out.Sessions, p.current())
	}
	slices.SortFunc(out.Sessions, func(a, b peerItem) int { return b.Expires.Compare(a.Expires) })
	return out, nil
}

func (h *peerHub) command(ctx context.Context, r Request) (any, error) {
	switch r.Action {
	case "peer_status":
		return h.status(ctx)
	case "peer_invite", "peer_probe":
		return h.send(ctx, r)
	}
	h.mu.Lock()
	p := h.items[r.SessionID]
	if p == nil {
		h.mu.Unlock()
		return nil, errSessionInvalid
	}
	item := p.item
	switch r.Action {
	case "peer_dismiss":
		if !activeState(item.State) {
			delete(h.items, r.SessionID)
			h.mu.Unlock()
			return item, nil
		}
	case "peer_cancel":
		if item.State == "waiting" || item.State == "running" && item.Kind == "probe" {
			out := p.finishLocked("cancelled", "", nil)
			h.mu.Unlock()
			return out, nil
		}
	}
	h.mu.Unlock()
	if !item.Incoming || item.State != "waiting" {
		return nil, errSessionInvalid
	}
	switch {
	case r.Action == "peer_join" && item.Kind == "invite" && r.Pair && r.Share:
		if r.Path == "" && h.spaces == "" {
			return nil, errSessionConsent
		}
	case r.Action == "peer_allow" && item.Kind == "probe" && r.Consent && r.probeLimits.within(p.offer.probeLimits):
		if r.ProbePath != "" && r.ProbePath != p.offer.Path {
			return nil, errSessionConsent
		}
	default:
		return nil, errSessionConsent
	}
	err := h.Local(ctx, func() error {
		if err := p.validate(ctx); err != nil {
			return err
		}
		if item.Kind == "invite" {
			if h.spaces != "" {
				var e error
				r.Path, e = h.manager.PrepareServiceSpace(ctx, r.Storage, r.Directory)
				if e != nil {
					return e
				}
			}
			_, e := h.manager.CheckLinkDestination(ctx, p.destination(r.Path))
			return e
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if p.item.State != "waiting" || p.ctx.Err() != nil || !p.offer.Expires.After(h.now()) {
		return nil, errSessionInvalid
	}
	p.item.State = "running"
	if item.Kind == "probe" {
		p.item.probeLimits = r.probeLimits
	}
	p.decision <- r
	return p.item, nil
}

func (h *peerHub) send(ctx context.Context, r Request) (peerItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	var view *tailnet.IdentityNetwork
	err := h.Local(ctx, func() error {
		var err error
		view, err = h.net.view(ctx)
		h.mu.Lock()
		ready := view.SameNode(h.listening)
		h.mu.Unlock()
		if err != nil || !ready {
			return errSessionUnavailable
		}
		if r.Action == "peer_invite" {
			if r.FolderID == "" || (r.Mode != "sendreceive" && r.Mode != "receiveonly") {
				return errSessionConsent
			}
			targets, e := h.net.targets(ctx)
			if e != nil || !slices.ContainsFunc(targets, func(t peerTarget) bool { return t.Node == r.Node && r.Node != "" }) {
				return errSessionInvalid
			}
			return nil
		}
		if !r.Consent || !r.probeLimits.within(probeLimits{"both", 64, 10}) || (r.ProbePath != "lan-tcp" && r.ProbePath != "tailnet") {
			return errSessionConsent
		}
		node, ok := h.net.bound(view, r.DeviceID)
		if !ok || node == "" || !h.manager.ProbePermitted() {
			return errSessionInvalid
		}
		r.Node = node
		_, paused, e := h.manager.PeerRouting(ctx, r.DeviceID)
		if e != nil || paused {
			return errSessionInvalid
		}
		if r.ProbePath == "lan-tcp" {
			if _, _, ok := h.net.lan(ctx, h.manager, r.DeviceID); !ok {
				return errSessionLAN
			}
		}
		return nil
	})
	if err != nil {
		return peerItem{}, err
	}
	raw, err := h.net.dial(view, ctx, r.Node)
	if err != nil {
		return peerItem{}, errSessionUnavailable
	}
	item, err := h.open(ctx, raw, view, r)
	if err != nil {
		raw.Close()
	}
	return item, err
}

func (p *session) destination(path string) syncthing.Request {
	return syncthing.Request{ID: p.offer.FolderID, DeviceID: p.peer, Mode: p.offer.Mode, Label: p.offer.Label, Path: path}
}

// validate runs under the manager gate at presentation, consent and use.
func (p *session) validate(ctx context.Context) error {
	h := p.hub
	if p.ctx.Err() != nil || ctx.Err() != nil || !p.offer.Expires.After(h.now()) {
		return errSessionInvalid
	}
	if self, _, err := h.manager.InviteIdentity(ctx); err != nil || self != p.self {
		return errSessionInvalid
	}
	if !h.net.verify(ctx, p.view, p.node, p.peer, p.ip, p.offer.Kind == "invite") {
		return errSessionInvalid
	}
	if p.offer.Kind == "invite" {
		if !p.incoming {
			space, _, err := h.manager.InviteSpace(ctx, p.offer.FolderID)
			if err != nil || space.Paused || space.Label != p.offer.Label || p.offer.Mode == "sendreceive" && space.Mode != "sendreceive" {
				return errSessionInvalid
			}
		}
		return nil
	}
	_, paused, e := h.manager.PeerRouting(ctx, p.peer)
	if e != nil || paused || !h.manager.ProbePermitted() {
		return errSessionInvalid
	}
	if p.offer.Path == "lan-tcp" {
		local, remote, ok := h.net.lan(ctx, h.manager, p.peer)
		if !ok || local != p.localLAN || remote != p.remoteLAN {
			return errSessionLAN
		}
	}
	return nil
}

func (p *session) check(ctx context.Context) error {
	return p.hub.Local(ctx, func() error { return p.validate(ctx) })
}

func (p *session) watch() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	timer := time.NewTimer(time.Until(p.offer.Expires))
	defer timer.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-timer.C:
			p.finish("expired", "本次设备请求已过期。", nil)
			return
		case <-tick.C:
			ctx, stop := context.WithTimeout(p.ctx, 3*time.Second)
			err := p.check(ctx)
			stop()
			if err != nil {
				p.finish("failed", errSessionInvalid.Error(), nil)
				return
			}
		}
	}
}
