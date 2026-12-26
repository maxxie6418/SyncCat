package shareinvite

import (
	"context"
	"crypto/hpke"
	"errors"
	"net/netip"
	"sync"
	"time"

	"synccat/agent/internal/syncthing"
)

type offerRef struct{ peer, id string }
type pendingOffer struct {
	reply    chan string
	progress *inspectProgress
}
type invitationBridge struct {
	engine  *syncthing.InviteBridge
	private hpke.PrivateKey
	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	waiting map[offerRef]pendingOffer
	lastUse time.Time
}

// Caller holds the main manager gate. No user data or main certificate is
// installed in this instance. Its identity lasts only for active invitations.
func (s *Service) ensureBridge(ctx context.Context) (*invitationBridge, error) {
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.closed {
		return nil, errNetwork
	}
	if b := s.bridge; b != nil && !b.engine.Retired() && b.engine.Renew() == nil {
		b.touch()
		return b, nil
	}
	b, err := s.manager.NewInviteBridge(ctx)
	if err != nil {
		return nil, err
	}
	return s.runBridge(b)
}

func (s *Service) runBridge(engine *syncthing.InviteBridge) (*invitationBridge, error) {
	private, err := inviteKEM.GenerateKey()
	if err != nil {
		engine.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &invitationBridge{engine: engine, private: private, cancel: cancel, done: make(chan struct{}), waiting: make(map[offerRef]pendingOffer), lastUse: time.Now()}
	s.bridge = b
	go b.serve(ctx, s)
	return b, nil
}

func (b *invitationBridge) stop() { b.cancel(); <-b.done }
func (b *invitationBridge) touch() {
	b.mu.Lock()
	b.lastUse = time.Now()
	b.mu.Unlock()
}

func (s *Service) acceptingOffers() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	active := false
	for token, inv := range s.links {
		if !inv.info.Expires.After(now) {
			delete(s.links, token)
			continue
		}
		if inv.info.Channel == channelST && !inv.complete {
			active = true
		}
	}
	return active
}

func (b *invitationBridge) serve(ctx context.Context, s *Service) {
	defer close(b.done)
	defer func() {
		// A replacement may already be issuing links. Retire only this
		// instance's links, outside the manager gate and bridge lock.
		s.mu.Lock()
		defer s.mu.Unlock()
		for token, inv := range s.links {
			if inv.bridge == b.engine {
				delete(s.links, token)
			}
		}
	}()
	defer b.cancel()
	defer b.engine.Close()
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	// A pending share is a snapshot, not a new user submission. Remember
	// replies until withdrawal and never publish unbounded responses.
	replied := make(map[offerRef]time.Time)
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.engine.Done():
			return
		case <-ticker.C:
		}
		accept := s.acceptingOffers()
		if !accept {
			s.bridgeMu.Lock()
			b.mu.Lock()
			idle := len(b.waiting) == 0 && time.Since(b.lastUse) > 2*time.Minute
			b.mu.Unlock()
			if idle && s.bridge == b {
				s.bridge = nil
			}
			s.bridgeMu.Unlock()
			if idle {
				return
			}
		}
		poll, stop := context.WithTimeout(ctx, 4*time.Second)
		offers, connected, err := b.engine.PollWithConnections(poll, accept)
		stop()
		b.mu.Lock()
		for ref, pending := range b.waiting {
			if pending.progress != nil {
				pending.progress.verifying.Store(connected[ref.id] == ref.peer)
			}
		}
		b.mu.Unlock()
		if err != nil {
			continue
		}
		visible := make(map[offerRef]bool)
		for _, o := range offers {
			key := offerRef{o.Peer, o.ID}
			visible[key] = true
			b.mu.Lock()
			ch := b.waiting[key].reply
			b.mu.Unlock()
			if ch != nil {
				select {
				case ch <- o.Label:
				default:
				}
				continue
			}
			if _, ok := replied[key]; ok || len(replied) >= 24 {
				continue
			}
			work, cancel := context.WithTimeout(ctx, 10*time.Second)
			if b.answer(work, s, o) {
				b.touch()
				replied[key] = time.Now()
			}
			cancel()
		}
		for key, since := range replied {
			if !visible[key] || time.Since(since) > 95*time.Second {
				remove, cancel := context.WithTimeout(ctx, 3*time.Second)
				err := b.engine.Withdraw(remove, key.id)
				cancel()
				if err == nil {
					delete(replied, key)
				}
			}
		}
	}
}

func (b *invitationBridge) answer(ctx context.Context, s *Service, o syncthing.InviteOffer) bool {
	envelope := envelopeContext{"request", o.Peer, b.engine.ID(), o.ID}
	var req offerRequest
	if envelope.open(b.private, o.Label, &req) != nil || req.Proof.Attempt != o.ID ||
		(req.Action != "inspect" && req.Action != "resume" && req.Action != "claim") {
		return false
	}
	token, ok := decodeToken(req.Proof.Token)
	if !ok {
		return false
	}
	if _, err := inviteKEM.NewPublicKey(req.ReplyKey); err != nil {
		return false
	}
	info, err := s.redeemVia(ctx, token, req.Action, req.Proof, netip.Addr{}, b.engine)
	result := offerReply{Info: info}
	switch {
	case err == nil:
	case errors.Is(err, errPassword):
		result.Error = "pin"
	case errors.Is(err, errLimited):
		result.Error = "limit"
	case errors.Is(err, errExpired):
		result.Error = "expired"
	case errors.Is(err, errUsed):
		result.Error = "used"
	case errors.Is(err, errProof):
		result.Error = "proof"
	default:
		result.Error = "network"
	}
	reply := envelopeContext{"reply", b.engine.ID(), o.Peer, o.ID}
	label, err := reply.seal(req.ReplyKey, result)
	return err == nil && b.engine.Offer(ctx, o.Peer, o.ID, label) == nil
}

func (r remoteInvite) exchangeOffer(ctx context.Context, action string, proof claim) (_ Info, err error) {
	defer func() { err = r.exchangeFailure(action, err) }()
	var b *invitationBridge
	reason := "busy"
	if err := r.service.Local(ctx, func() error {
		var err error
		reason = "engine"
		b, err = r.service.ensureBridge(ctx)
		return err
	}); err != nil {
		return Info{}, failed(err, channelST, "connect", reason)
	}
	peer := r.link.BridgeID
	if peer == b.engine.ID() {
		return Info{}, errProof
	}
	if err := b.engine.Connect(ctx, peer); err != nil {
		return Info{}, failed(errNetwork, channelST, "connect", "session")
	}
	key, err := inviteKEM.GenerateKey()
	if err != nil {
		return Info{}, errProof
	}
	env := envelopeContext{"request", b.engine.ID(), peer, proof.Attempt}
	label, err := env.seal(r.link.BridgeKey, offerRequest{action, key.PublicKey().Bytes(), proof})
	if err != nil {
		return Info{}, err
	}
	wait := make(chan string, 1)
	ref := offerRef{peer, proof.Attempt}
	progress, _ := ctx.Value(inspectProgressKey{}).(*inspectProgress)
	b.mu.Lock()
	b.waiting[ref] = pendingOffer{reply: wait, progress: progress}
	b.mu.Unlock()
	defer func() {
		remove, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = b.engine.Withdraw(remove, ref.id)
		b.mu.Lock()
		delete(b.waiting, ref)
		b.lastUse = time.Now()
		b.mu.Unlock()
	}()
	if err = b.engine.Offer(ctx, peer, ref.id, label); err != nil {
		return Info{}, failed(errNetwork, channelST, "verify", "publish")
	}
	select {
	case <-ctx.Done():
		return Info{}, failed(errNetwork, channelST, "connect", networkReason(ctx.Err()))
	case <-b.done:
		return Info{}, failed(errNetwork, channelST, "connect", "session")
	case data := <-wait:
		if b.engine.Retired() {
			return Info{}, failed(errNetwork, channelST, "connect", "session")
		}
		var result offerReply
		reply := envelopeContext{"reply", peer, b.engine.ID(), ref.id}
		if reply.open(key, data, &result) != nil {
			return Info{}, errProof
		}
		switch result.Error {
		case "pin":
			return Info{}, errPassword
		case "limit":
			return Info{}, errLimited
		case "expired":
			return Info{}, errExpired
		case "proof":
			return Info{}, errProof
		case "used":
			return Info{}, errUsed
		case "":
			if r.validInfo(result.Info) {
				return result.Info, nil
			}
			return Info{}, failed(errProof, channelST, "verify", "response")
		case "network":
			return Info{}, failed(errNetwork, channelST, "verify", "sender")
		default:
			return Info{}, failed(errNetwork, channelST, "verify", "response")
		}
	}
}
