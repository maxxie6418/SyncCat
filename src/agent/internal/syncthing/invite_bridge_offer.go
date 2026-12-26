package syncthing

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Syncthing 2.1.7 limits each BEP folder label to 1024 characters. Only
// complete encrypted raw-base64url envelopes are passed to the application.
// The application must authenticate both the envelope and the peer.
const (
	bridgePart  = 1024
	bridgeParts = 8
)

var (
	bridgeID    = regexp.MustCompile("^[0-9a-f]{32}$")
	bridgeLabel = regexp.MustCompile("^[A-Za-z0-9_-]+$")
)

type InviteOffer struct{ Peer, ID, Label string }

func (o InviteOffer) count() int { return (len(o.Label) + bridgePart - 1) / bridgePart }

func (o InviteOffer) fragment(sender string, index int) string {
	// Include the sender so a response can use the request ID without
	// configuring the other party's folder locally.
	return "sc1-" + sender + "-" + o.ID + "-" + string([]byte{byte('0' + index), byte('0' + o.count())})
}

func (b *InviteBridge) Offer(ctx context.Context, peer, id, label string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return err
	}
	_, ok := b.peers[peer]
	if !ok || !bridgeID.MatchString(id) || len(label) > bridgePart*bridgeParts || !bridgeLabel.MatchString(label) {
		return errBridgeInvalid
	}
	offer := InviteOffer{peer, id, label}
	if prior, ok := b.sent[id]; ok {
		if prior != offer {
			return errBridgeInvalid
		}
		return nil
	}
	if len(b.sent) >= bridgeOffers {
		return errBridgeLimit
	}
	folders := make([]map[string]any, offer.count())
	for i := range folders {
		folders[i] = map[string]any{
			"id":    offer.fragment(b.id, i),
			"path":  filepath.Join(b.engine.root, "empty", id+string(byte('0'+i))),
			"label": label[i*bridgePart : min((i+1)*bridgePart, len(label))],
			"type":  "sendonly", "paused": true, "fsWatcherEnabled": false, "rescanIntervalS": 0,
			"devices": []folderMember{{DeviceID: b.id}, {DeviceID: peer}},
		}
	}
	// PUT /config/folders upserts this batch. It does NOT remove old ones.
	b.sent[id] = offer
	if err := b.engine.rest(ctx, "PUT", "config/folders", folders, nil); err != nil {
		// A context timeout can race an accepted write. A withdrawal uses
		// idempotent per-ID DELETE, never PUT of an empty list.
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if b.withdraw(cleanup, id) != nil {
			b.closeLocked()
		}
		return err
	}
	b.peers[peer] = time.Now().Add(bridgeCandidateLife)
	return nil
}

func (b *InviteBridge) Withdraw(ctx context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return err
	}
	return b.withdraw(ctx, id)
}

func (b *InviteBridge) withdraw(ctx context.Context, id string) error {
	offer, ok := b.sent[id]
	if !ok {
		return nil
	}
	for i := range offer.count() {
		err := b.engine.rest(ctx, "DELETE", "config/folders/"+offer.fragment(b.id, i), nil, nil)
		if err != nil {
			return err
		}
	}
	delete(b.sent, id)
	return nil
}

// Poll admits a bounded number of untrusted candidates only when accept is
// set. Returned offers are snapshots and may repeat. They grant no authority.
func (b *InviteBridge) Poll(ctx context.Context, accept bool) ([]InviteOffer, error) {
	offers, _, err := b.PollWithConnections(ctx, accept)
	return offers, err
}

// PollWithConnections also reports each published local offer ID whose
// destination was connected in this poll. This is transport evidence only,
// not proof that the peer received or accepted the offer.
func (b *InviteBridge) PollWithConnections(ctx context.Context, accept bool) ([]InviteOffer, map[string]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.active(); err != nil {
		return nil, nil, err
	}
	if err := b.dropExpired(ctx); err != nil {
		return nil, nil, err
	}
	if accept {
		if err := b.admit(ctx); err != nil {
			return nil, nil, err
		}
	}
	if len(b.peers) == 0 {
		return nil, nil, nil
	}
	conns, err := b.engine.connections(ctx)
	if err != nil {
		return nil, nil, err
	}
	online := make(map[string]bool)
	for id := range b.peers {
		if conns.Connections[id].Connected {
			online[id] = true
		}
	}
	if len(online) == 0 {
		return nil, nil, nil
	}
	offers, err := b.engine.invitations(ctx)
	if err != nil {
		return nil, nil, err
	}
	// Cap each untrusted candidate separately. A flood of unrelated
	// folders must not prevent another peer's invitation from arriving.
	counts := make(map[string]int)
	for _, o := range offers {
		if online[o.DeviceID] {
			counts[o.DeviceID]++
			if counts[o.DeviceID] > bridgeOffers*bridgeParts {
				if err := b.forget(ctx, o.DeviceID); err != nil {
					return nil, nil, err
				}
				delete(online, o.DeviceID)
			}
		}
	}
	connected := make(map[string]string)
	for id, offer := range b.sent {
		// Syncthing 2.1.7 can briefly report Connected after Hello even
		// when the other end has not admitted this device. Require a
		// started primary session with traffic in both directions.
		peer := conns.Connections[offer.Peer]
		session := peer.mainConnection()
		if online[offer.Peer] && !peer.Paused && !session.StartedAt.IsZero() && session.InBytes > 0 && session.OutBytes > 0 {
			connected[id] = offer.Peer
		}
	}
	return bridgeAssemble(offers, online), connected, nil
}

func bridgeAssemble(in []Invitation, online map[string]bool) []InviteOffer {
	type key struct{ peer, id string }
	type parts struct {
		count   int
		data    [bridgeParts]string
		invalid bool
	}
	batches := make(map[key]*parts)
	var result []InviteOffer
	for _, o := range in {
		if !online[o.DeviceID] || o.Encrypted || o.RemoteEncrypted || o.Label == o.FolderID || len(o.Label) > bridgePart || !bridgeLabel.MatchString(o.Label) {
			continue
		}
		s, ok := strings.CutPrefix(o.FolderID, "sc1-"+o.DeviceID+"-")
		if !ok || len(s) != 35 || s[32] != '-' || !bridgeID.MatchString(s[:32]) {
			continue
		}
		n, total := int(s[33])-'0', int(s[34])-'0'
		if n < 0 || n >= total || total > bridgeParts || n+1 < total && len(o.Label) != bridgePart {
			continue
		}
		k := key{o.DeviceID, s[:32]}
		p := batches[k]
		if p == nil {
			p = &parts{count: total}
			batches[k] = p
		}
		if p.count != total || p.data[n] != "" {
			p.invalid = true
		}
		p.data[n] = o.Label
	}
	for k, p := range batches {
		if p.invalid {
			continue
		}
		ok := true
		for _, part := range p.data[:p.count] {
			if part == "" {
				ok = false
				break
			}
		}
		if ok {
			result = append(result, InviteOffer{k.peer, k.id, strings.Join(p.data[:p.count], "")})
		}
	}
	return result
}
