package shareinvite

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

const (
	inviteALPN = "synccat-invite/1"
	probeALPN  = "synccat-probe/1"
	maxFrame   = 16 << 10
)

type peerHello struct {
	Device  string `json:"device"`
	Node    string `json:"node"`
	Target  string `json:"target"`
	Network string `json:"network"`
}
type peerAck struct {
	ID string `json:"id"`
}
type peerDecision struct {
	ID string `json:"id"`
	probeLimits
	Signature []byte `json:"signature,omitempty"`
}

// Read exactly one canonical frame. No decoder may buffer the first bytes
// of the following binary probe. Re-encoding rejects duplicate, unknown or
// incorrectly cased keys, including a second representation of a grant.
func readFrame(r io.Reader, v any) error {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > maxFrame {
		return errProof
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	if !utf8.Valid(data) || json.Unmarshal(data, v) != nil {
		return errProof
	}
	check, err := json.Marshal(v)
	if err != nil || !bytes.Equal(check, data) {
		return errProof
	}
	return nil
}

func writeFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) == 0 || len(raw) > maxFrame {
		return errProof
	}
	buf := binary.BigEndian.AppendUint16(nil, uint16(len(raw)))
	n, err := w.Write(append(buf, raw...))
	if err == nil && n != len(raw)+2 {
		return io.ErrShortWrite
	}
	return err
}

func (p *session) authenticate(ctx context.Context, raw net.Conn, r Request) error {
	h := p.hub
	addr, err := netip.ParseAddrPort(raw.RemoteAddr().String())
	if err != nil || !isTailnet(addr.Addr()) || addr.Addr().Zone() != "" {
		return errProof
	}
	p.ip = addr.Addr().Unmap()
	for _, peer := range p.view.Peers {
		if slices.Contains(peer.Addresses, p.ip) && peer.Online {
			if p.node != "" {
				return errProof
			}
			p.node = peer.Node
		}
	}
	if p.node == "" || p.node == p.view.Self || !p.incoming && p.node != r.Node {
		return errProof
	}
	if err = h.Local(ctx, func() error {
		var e error
		p.self, p.cert, e = h.manager.InviteIdentity(ctx)
		return e
	}); err != nil {
		return err
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{p.cert},
		NextProtos: []string{inviteALPN, probeALPN}, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 || (state.NegotiatedProtocol != inviteALPN && state.NegotiatedProtocol != probeALPN) ||
				syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, p.self) {
				return errProof
			}
			if r.Action == "peer_probe" && !syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, r.DeviceID) {
				return errProof
			}
			return nil
		},
	}
	if p.incoming {
		cfg.ClientAuth = tls.RequireAnyClientCert
		p.conn = tls.Server(raw, cfg)
	} else {
		// Devices use self-signed Syncthing leaves. Verify the certificate
		// against the peer ID and the pinned node before any offer is sent.
		cfg.InsecureSkipVerify = true
		if r.Action == "peer_probe" {
			cfg.NextProtos = []string{probeALPN}
		} else {
			cfg.NextProtos = []string{inviteALPN}
		}
		p.conn = tls.Client(raw, cfg)
	}
	if err = p.conn.HandshakeContext(ctx); err != nil {
		return err
	}
	state := p.conn.ConnectionState()
	mine := peerHello{p.self, p.view.Self, p.node, p.view.Tailnet}
	if !p.incoming && writeFrame(p.conn, mine) != nil {
		return errProof
	}
	var other peerHello
	if readFrame(p.conn, &other) != nil || other.Target != p.view.Self || other.Node != p.node || other.Network != p.view.Tailnet ||
		len(other.Device) != 63 || !syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, other.Device) {
		return errProof
	}
	p.peer = other.Device
	owned := state.NegotiatedProtocol == inviteALPN
	if !owned && !p.incoming && p.peer != r.DeviceID {
		return errProof
	}
	err = h.Local(ctx, func() error {
		device, e := h.manager.DeviceID(p.peer)
		if e != nil || device != p.peer || !h.net.verify(ctx, p.view, p.node, device, p.ip, owned) {
			return errProof
		}
		peers, e := h.manager.PairedDevices(ctx)
		if e != nil {
			return e
		}
		for _, candidate := range peers {
			if candidate.ID == device {
				if owned || candidate.Paused || !h.manager.ProbePermitted() {
					return errProof
				}
				return nil
			}
		}
		if !owned {
			return errProof
		}
		return nil
	})
	if err != nil {
		return err
	}
	if p.incoming {
		return writeFrame(p.conn, mine)
	}
	return nil
}

func (p *session) prepare(ctx context.Context, r Request) error {
	h := p.hub
	state := p.conn.ConnectionState()
	sid, err := state.ExportKeyingMaterial("EXPORTER-SyncCat-Session-v1", []byte(state.NegotiatedProtocol), 24)
	if err != nil {
		return errProof
	}
	id := base64.RawURLEncoding.EncodeToString(sid)
	kind, ttl := "invite", lifetime
	if state.NegotiatedProtocol == probeALPN {
		kind, ttl = "probe", 2*time.Minute
	}
	if p.incoming {
		if readFrame(p.conn, &p.offer) != nil {
			return errProof
		}
	} else {
		p.offer = sessionOffer{SessionID: id, Kind: kind, Expires: h.now().Add(ttl).UTC()}
		if kind == "invite" {
			err = h.Local(ctx, func() error {
				space, _, err := h.manager.InviteSpace(ctx, r.FolderID)
				if err != nil {
					return err
				}
				p.offer.FolderID, p.offer.Label, p.offer.Mode = space.ID, space.Label, r.Mode
				if space.Mode != "sendreceive" {
					p.offer.Mode = "receiveonly"
				}
				return nil
			})
			if err != nil {
				return err
			}
		} else {
			p.offer.Path, p.offer.probeLimits = r.ProbePath, r.probeLimits
		}
	}
	q := p.offer
	if q.SessionID != id || q.Kind != kind || !q.Expires.After(h.now()) || q.Expires.After(h.now().Add(ttl+5*time.Second)) {
		return errProof
	}
	if kind == "invite" {
		if q.FolderID == "" || len(q.FolderID) > 128 || len(q.Label) > 512 || strings.IndexFunc(q.FolderID+q.Label, unicode.IsControl) >= 0 ||
			strings.ContainsAny(q.FolderID, "/\\") || (q.Mode != "sendreceive" && q.Mode != "receiveonly") || q.Path != "" || q.probeLimits != (probeLimits{}) {
			return errProof
		}
	} else {
		if q.FolderID != "" || q.Mode != "" || q.Label != "" || (q.Path != "tailnet" && q.Path != "lan-tcp") || !q.probeLimits.within(probeLimits{"both", 64, 10}) {
			return errProof
		}
		if q.Path == "lan-tcp" {
			if err = h.Local(ctx, func() error {
				var ok bool
				p.localLAN, p.remoteLAN, ok = h.net.lan(ctx, h.manager, p.peer)
				if !ok {
					return errSessionLAN
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return p.check(ctx)
}

func (h *peerHub) open(ctx context.Context, raw net.Conn, view *tailnet.IdentityNetwork, r Request) (peerItem, error) {
	p := &session{hub: h, view: view, incoming: r.Action == "", decision: make(chan Request, 1)}
	p.ctx, p.cancel = context.WithCancel(h.ctx)
	// Local command deadlines govern establishment only. Waiting for the
	// other user's choice must never hold a browser request or manager gate.
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	ready := false
	defer func() {
		if !ready {
			p.cancel()
		}
	}()
	if raw.SetDeadline(time.Now().Add(8*time.Second)) != nil || p.authenticate(ctx, raw, r) != nil {
		return peerItem{}, errSessionUnavailable
	}
	if err := p.prepare(ctx, r); err != nil {
		if errors.Is(err, errSessionLAN) {
			return peerItem{}, err
		}
		return peerItem{}, errSessionInvalid
	}
	var name string
	for _, peer := range view.Peers {
		if peer.Node == p.node {
			name = peer.Name
		}
	}
	if err := h.register(p, name); err != nil {
		return peerItem{}, err
	}
	var ack peerAck
	var err error
	if p.incoming {
		err = writeFrame(p.conn, peerAck{p.offer.SessionID})
	} else if writeFrame(p.conn, p.offer) != nil || readFrame(p.conn, &ack) != nil || ack.ID != p.offer.SessionID {
		err = errSessionUnavailable
	}
	if err != nil || !stop() || ctx.Err() != nil || raw.SetDeadline(p.offer.Expires) != nil {
		p.finish("failed", errSessionUnavailable.Error(), nil)
		return peerItem{}, errSessionUnavailable
	}
	h.mu.Lock()
	if p.ctx.Err() != nil || !p.view.SameNode(h.listening) {
		h.mu.Unlock()
		return peerItem{}, errSessionInvalid
	}
	ready = true
	h.wg.Go(p.run)
	h.mu.Unlock()
	return p.current(), nil
}

func (p *session) run() {
	raw := p.conn.NetConn()
	stop := context.AfterFunc(p.ctx, func() { raw.Close() })
	defer func() { stop(); raw.Close(); p.cancel() }()
	done := make(chan struct{})
	go func() { defer close(done); p.watch() }()
	defer func() { p.cancel(); <-done }()
	var report *connectivity.ProbeReport
	var err error
	if p.incoming {
		report, err = p.receive()
	} else {
		report, err = p.issue()
	}
	switch {
	case err == nil:
		p.finish("complete", "", report)
	case !p.hub.now().Before(p.offer.Expires):
		p.finish("expired", "本次设备请求已过期。", nil)
	case p.current().State == "waiting":
		p.finish("cancelled", "对方已取消、拒绝或断开连接。", nil)
	case p.offer.Kind == "invite":
		p.finish("failed", "邀请未完成，请核对两端的设备、共享和目录状态。已登记的关系会保留。", nil)
	default:
		p.finish("failed", "测速已停止，请核对两端授权和网络路径。", nil)
	}
}

// Only a signature crosses the stream. The claim secret is derived locally
// from this TLS session and every field of the accepted invitation.
func (p *session) claim() (claim, error) {
	state := p.conn.ConnectionState()
	scope, err := json.Marshal(p.offer)
	if err != nil {
		return claim{}, err
	}
	token, err := state.ExportKeyingMaterial("EXPORTER-SyncCat-DirectedClaim-v1", scope, 32)
	if err != nil {
		return claim{}, err
	}
	c := claim{Token: base64.RawURLEncoding.EncodeToString(token), Device: p.peer, Certificate: state.PeerCertificates[0].Raw}
	if p.incoming {
		c.Device, c.Certificate = p.self, p.cert.Certificate[0]
		err = c.sign(p.peer, p.cert)
	}
	return c, err
}

func (p *session) receive() (*connectivity.ProbeReport, error) {
	// One outstanding read detects withdrawal and disconnection while the
	// chooser is open. It must finish before the binary stream takes over.
	ack := make(chan error, 1)
	go func() {
		var response peerAck
		err := readFrame(p.conn, &response)
		if err == nil && response.ID != p.offer.SessionID {
			err = errProof
		}
		ack <- err
	}()
	var request Request
	select {
	case <-p.ctx.Done():
		return nil, errSessionInvalid
	case <-ack:
		return nil, errSessionInvalid
	case request = <-p.decision:
	}
	if err := p.check(p.ctx); err != nil {
		return nil, err
	}
	decision := peerDecision{ID: p.offer.SessionID}
	if p.offer.Kind == "invite" {
		c, e := p.claim()
		if e != nil {
			return nil, e
		}
		decision.Signature = c.Signature
	} else {
		decision.probeLimits = request.probeLimits
	}
	if err := p.conn.SetDeadline(minTime(p.offer.Expires, time.Now().Add(15*time.Second))); err != nil {
		return nil, err
	}
	if err := writeFrame(p.conn, decision); err != nil {
		return nil, err
	}
	if err := <-ack; err != nil {
		return nil, err
	}
	if p.offer.Kind == "probe" {
		return p.measure(decision.probeLimits)
	}
	err := p.withBinding(func(ctx context.Context) error {
		return p.hub.Local(ctx, func() error {
			h := p.hub
			if p.validate(ctx) != nil || !h.tailnet.Verify(ctx, p.ip) {
				return errProof
			}
			added, err := h.manager.JoinLinkSpace(ctx, p.destination(request.Path), nil)
			if err != nil {
				return err
			}
			return h.bindDevice(ctx, p.peer, p.ip, added)
		})
	})
	if err != nil {
		return nil, err
	}
	return nil, writeFrame(p.conn, peerAck{p.offer.SessionID})
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *session) withBinding(f func(context.Context) error) error {
	h := p.hub
	if h.tailnet.Capture == nil || h.tailnet.Verify == nil || h.tailnet.Bind == nil {
		return errProof
	}
	ctx, cancel := context.WithTimeout(p.ctx, 12*time.Second)
	defer cancel()
	if err := h.Local(ctx, func() error {
		if p.validate(ctx) != nil {
			return errProof
		}
		ctx = h.tailnet.Capture(ctx, false)(ctx, p.ip)
		return nil
	}); err != nil {
		return err
	}
	return f(ctx)
}

func (p *session) issue() (*connectivity.ProbeReport, error) {
	var d peerDecision
	if err := readFrame(p.conn, &d); err != nil || d.ID != p.offer.SessionID {
		return nil, errProof
	}
	if p.offer.Kind == "probe" {
		if len(d.Signature) != 0 || !d.probeLimits.within(p.offer.probeLimits) {
			return nil, errProof
		}
	} else if len(d.Signature) == 0 || d.probeLimits != (probeLimits{}) {
		return nil, errProof
	}
	h := p.hub
	h.mu.Lock()
	if p.item.State != "waiting" || p.ctx.Err() != nil || !p.offer.Expires.After(h.now()) {
		h.mu.Unlock()
		return nil, errSessionInvalid
	}
	p.item.State = "running"
	p.item.probeLimits = d.probeLimits
	h.mu.Unlock()
	if err := p.conn.SetDeadline(minTime(p.offer.Expires, time.Now().Add(20*time.Second))); err != nil {
		return nil, err
	}
	if p.offer.Kind == "invite" {
		c, err := p.claim()
		if err != nil {
			return nil, err
		}
		c.Signature = d.Signature
		err = p.withBinding(func(ctx context.Context) error {
			info := Info{FolderID: p.offer.FolderID, Label: p.offer.Label, Mode: p.offer.Mode, Expires: p.offer.Expires, Port: h.tailnet.SyncPort}
			target := &audience{device: p.peer, verify: func(ctx context.Context, ip netip.Addr, device string) bool {
				return ip == p.ip && device == p.peer && p.validate(ctx) == nil
			}}
			_, err := h.grant(ctx, &record{target: target, issuer: p.self, info: info}, info, c, p.ip)
			return err
		})
		if err != nil {
			return nil, err
		}
	} else if err := p.check(p.ctx); err != nil {
		return nil, err
	}
	if err := writeFrame(p.conn, peerAck{p.offer.SessionID}); err != nil {
		return nil, err
	}
	if p.offer.Kind == "probe" {
		return p.measure(d.probeLimits)
	}
	var ack peerAck
	if readFrame(p.conn, &ack) != nil || ack.ID != p.offer.SessionID {
		return nil, errSessionInvalid
	}
	return nil, nil
}

func (p *session) measure(allowed probeLimits) (*connectivity.ProbeReport, error) {
	if err := p.check(p.ctx); err != nil {
		return nil, err
	}
	cfg := connectivity.ProbeConfig{
		Initiator: !p.incoming, SessionID: p.offer.SessionID, LocalID: p.self, PeerID: p.peer,
		Path: p.offer.Path, Direction: allowed.Direction, MaxBytes: int64(allowed.MaxMiB) << 20,
		Duration: time.Duration(allowed.Seconds) * time.Second, Certificate: p.cert, LocalIP: p.localLAN, PeerIP: p.remoteLAN,
	}
	report, err := connectivity.RunProbe(p.ctx, p.conn, cfg)
	if err != nil {
		return nil, err
	}
	// A short measurement may finish between two periodic authorization checks.
	if err := p.check(p.ctx); err != nil {
		return nil, err
	}
	return &report, nil
}
