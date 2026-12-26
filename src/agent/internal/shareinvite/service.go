// Package shareinvite exchanges one-time permission to join a SyncCat space.
// Syncthing continues to authenticate synchronization connections and transfer files.
package shareinvite

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"synccat/agent/internal/syncthing"
)

const (
	lifetime     = 15 * time.Minute
	linkLifetime = 2 * time.Hour
	maxCode      = 8192
	prefix       = "synccat://join/"
)

var (
	errExpired  = errors.New("邀请已失效，请让发送方重新生成链接。")
	errPassword = errors.New("邀请识别码不正确。")
	errUsed     = errors.New("此邀请已被另一台设备使用。")
	errLimited  = errors.New("识别码累计输错 5 次，邀请已失效，请重新生成链接。")
	errNetwork  = errors.New("暂时无法连接发送方，请确认对方在线和邀请网络可达。")
	errProof    = errors.New("无法核验邀请设备的身份。")
	errBinding  = errors.New("空间已登记，请在 Tailnet 可用后重试绑定。")
)

type Info struct {
	Channel        string    `json:"channel,omitempty"`
	SourceName     string    `json:"sourceName,omitempty"`
	SourceDeviceID string    `json:"sourceDeviceId,omitempty"`
	SourceOnline   bool      `json:"sourceOnline,omitempty"`
	FolderID       string    `json:"folderId"`
	Label          string    `json:"label"`
	Mode           string    `json:"mode"`
	Password       bool      `json:"requiresPassword"`
	Expires        time.Time `json:"expiresAt"`
	Port           uint16    `json:"syncPort,omitempty"`
}

type Created struct {
	Link string `json:"link"`
	Code string `json:"code"`
	Info
}

type Request struct {
	Channel   string `json:"channel,omitempty"`
	PendingID string `json:"pendingId,omitempty"`
	PeerFields
	Action    string `json:"action"`
	FolderID  string `json:"folderId,omitempty"`
	Link      string `json:"link,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Password  string `json:"password,omitempty"`
	Path      string `json:"-"`
	Directory string `json:"directory,omitempty"`
	Storage   string `json:"storage,omitempty"`
}

// An audience can only be attached by an authenticated in-process caller.
// The public request and legacy invitation wire format cannot select one.
type audience struct {
	endpoint endpoint
	device   string
	verify   func(context.Context, netip.Addr, string) bool
}

type record struct {
	receipt  string
	target   *audience
	bridge   *syncthing.InviteBridge
	issuer   string
	info     Info
	salt     []byte
	password []byte
	claimant string
	complete bool
	added    bool
	failures int
	attempts [5]string
}

// Only a device created by this specific invitation may complete a failed
// automatic binding. Keep the token digest, never the link or password.
type pendingBinding struct {
	token                    [32]byte
	issuer, receiver, folder string
}

// Tailnet callbacks are called with the same gate used by the desktop agent.
type Tailnet struct {
	Listen   func(context.Context, string) (net.Listener, netip.Addr, error)
	Dialer   func(context.Context) func(context.Context, string, string) (net.Conn, error)
	Capture  func(context.Context, bool) func(context.Context, netip.Addr) context.Context
	Verify   func(context.Context, netip.Addr) bool
	Bind     func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error
	SyncPort uint16
}

type Service struct {
	receipts receipts
	peers    *peerHub
	jobs     asyncInvites
	bridgeMu sync.Mutex
	bridge   *invitationBridge
	closed   bool
	manager  *syncthing.Manager
	gate     chan struct{}
	origin   string
	spaces   string
	tailnet  Tailnet
	pending  map[pendingBinding]time.Time // protected by the local manager gate

	mu    sync.Mutex
	links map[[32]byte]*record
	now   func() time.Time

	wireMu     sync.Mutex
	wire       *http.Server
	tailWire   *http.Server
	nativePort string
	tailPort   string
	tailAddr   netip.Addr
}

func New(manager *syncthing.Manager, gate chan struct{}, origin, spaces string, tailnet Tailnet) *Service {
	return &Service{manager: manager, gate: gate, origin: strings.TrimSuffix(origin, "/"), spaces: spaces,
		tailnet: tailnet, links: make(map[[32]byte]*record), pending: make(map[pendingBinding]time.Time), now: time.Now}
}

func (s *Service) Local(ctx context.Context, operation func() error) error {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
		return operation()
	case <-ctx.Done():
		return errors.New("管理服务繁忙，请重试。")
	}
}

func (s *Service) Close() {
	s.jobs.close()
	s.bridgeMu.Lock()
	s.closed = true
	bridge := s.bridge
	s.bridge = nil
	s.bridgeMu.Unlock()
	if bridge != nil {
		bridge.stop()
	}
	if s.peers != nil {
		s.peers.close()
	}
	s.wireMu.Lock()
	defer s.wireMu.Unlock()
	if s.wire != nil {
		_ = s.wire.Close()
	}
	if s.tailWire != nil {
		_ = s.tailWire.Close()
	}
}

func (s *Service) Command(ctx context.Context, request Request) (any, error) {
	if strings.HasPrefix(request.Action, "peer_") {
		if s.peers == nil {
			return nil, errSessionUnavailable
		}
		return s.peers.command(ctx, request)
	}
	if request.Action == "cancel_inspect" {
		s.jobs.cancelInspect(request.PendingID)
		return nil, nil
	}
	if request.Action == "poll" {
		return s.jobs.poll(request.PendingID)
	}
	if request.Action == "join" || request.Action == "inspect" {
		packet, err := parseLink(request.Link)
		if err != nil {
			return nil, err
		}
		if packet.Version == 2 && !validPassword(request.Password) {
			return nil, failed(errPINFormat, packet.Channel, "link", "invalid_pin")
		}
		// A retired bridge cannot answer discovery. Report expiry without
		// opening a connection. The sender still enforces its own deadline.
		if packet.Version == 2 && !packet.Expires.After(s.now()) {
			return nil, failed(errExpired, packet.Channel, "link", "expired")
		}
		if packet.Channel == channelST {
			return s.jobs.start(request.Action == "inspect", func(ctx context.Context) (any, error) { return s.execute(ctx, request) })
		}
	}
	return s.execute(ctx, request)
}

func (s *Service) execute(ctx context.Context, request Request) (any, error) {
	switch request.Action {
	case "create":
		return s.create(ctx, request)
	case "revoke":
		s.mu.Lock()
		defer s.mu.Unlock()
		for token, invite := range s.links {
			if invite.info.FolderID == request.FolderID && !invite.complete && !invite.added {
				delete(s.links, token)
			}
		}
		return nil, nil
	case "inspect":
		remote, err := s.remote(ctx, request.Link)
		if err != nil {
			return nil, err
		}
		rec := s.receipts.get(remote.link)
		if rec.done {
			return nil, failed(errUsed, remote.link.Channel, "verify", "used")
		}
		info, _, err := remote.preview(ctx, request.Password, rec.nonce != "")
		if err == nil {
			if remote.link.Channel == channelST && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			s.receipts.remember(remote.link, info, time.Now())
		}
		return info, err
	case "join":
		packet, err := parseLink(request.Link)
		if err != nil {
			return nil, err
		}
		if packet.Version == 2 {
			rec := s.receipts.get(packet)
			if rec.done {
				return nil, failed(errUsed, packet.Channel, "claim", "used")
			}
			if rec.nonce == "" {
				return nil, failed(errors.New("请先查看邀请并确认来源设备。"), packet.Channel, "verify", "preview_required")
			}
		}
		return s.join(ctx, request)
	default:
		return nil, errors.New("未知的链接邀请操作。")
	}
}

func passwordHash(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 100000, 32)
}

func validPassword(password string) bool {
	if len(password) != 4 {
		return false
	}
	for _, ch := range password {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func (s *Service) create(ctx context.Context, request Request) (Created, error) {
	return s.createFor(ctx, request, nil)
}

func (s *Service) createFor(ctx context.Context, request Request, target *audience) (Created, error) {
	if target != nil {
		if target.device == "" || target.verify == nil || s.tailnet.Verify == nil {
			return Created{}, errProof
		}
		pinned := *target
		target = &pinned
	}
	if request.Mode != "sendreceive" && request.Mode != "receiveonly" {
		return Created{}, errors.New("请选择邀请的同步模式。")
	}
	if target == nil && !validPassword(request.Password) {
		return Created{}, errPINFormat
	}
	var salt, password []byte
	if request.Password != "" {
		if !validPassword(request.Password) {
			return Created{}, errPINFormat
		}
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return Created{}, err
		}
		var err error
		password, err = passwordHash(request.Password, salt)
		if err != nil {
			return Created{}, err
		}
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	var packet link
	var info Info
	var bridge *syncthing.InviteBridge
	err := s.Local(ctx, func() error {
		device, pair, err := s.manager.InviteIdentity(ctx)
		if err != nil {
			return err
		}
		space, port, err := s.manager.InviteSpace(ctx, request.FolderID)
		if err != nil {
			return err
		}
		packet = link{Version: 1, Issuer: device}
		ttl := lifetime
		if target == nil {
			ttl = linkLifetime
			packet.Version = 2
			packet.Channel = request.Channel
			if packet.Channel == "" {
				packet.Channel = channelLAN
				if s.spaces != "" {
					packet.Channel = channelHTTPS
				}
			}
			if packet.Channel == channelST {
				b, e := s.ensureBridge(ctx)
				if e != nil {
					return e
				}
				bridge = b.engine
				packet.BridgeID, packet.BridgeKey = b.engine.ID(), b.private.PublicKey().Bytes()
			} else {
				packet.Endpoints, err = s.endpoints(ctx, pair, packet.Channel)
				if err != nil {
					return err
				}
			}
		} else {
			// A targeted offer must use an existing pinned Tailnet endpoint.
			// Do not open the legacy LAN listener even as a fallback.
			if !target.endpoint.Pinned || !target.endpoint.valid() || !isTailnet(target.endpoint.ip()) {
				return errNetwork
			}
			packet.Endpoints = []endpoint{target.endpoint}
		}
		mode := request.Mode
		if space.Mode != "sendreceive" {
			mode = "receiveonly"
		}
		packet.Token = base64.RawURLEncoding.EncodeToString(secret)
		expires := s.now().Add(ttl).UTC()
		if packet.Version == 2 {
			packet.Expires = expires
			packet.Certificate = pair.Certificate[0]
			packet.Signature, err = signData(pair, packet.proof())
			if err != nil {
				return err
			}
		}
		info = Info{FolderID: space.ID, Label: space.Label, Mode: mode, Password: password != nil,
			Expires: expires, Port: port, Channel: packet.Channel}
		if target == nil {
			info.SourceDeviceID = device
			info.SourceName, err = s.manager.LocalName(ctx)
			if err != nil {
				return err
			}
			info.SourceOnline = true
		}
		return nil
	})
	if err != nil {
		return Created{}, err
	}
	data, err := json.Marshal(packet)
	if err != nil {
		return Created{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(data)
	if len(code) > maxCode {
		return Created{}, errProof
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if bridge != nil && bridge.Retired() {
		return Created{}, errExpired
	}
	for token, prior := range s.links {
		if !prior.info.Expires.After(s.now()) {
			delete(s.links, token)
		}
	}
	s.links[sha256.Sum256(secret)] = &record{target: target, bridge: bridge, issuer: packet.Issuer, info: info, salt: salt, password: password}
	address := prefix + code
	if s.origin != "" && packet.Channel == channelHTTPS {
		address = s.origin + "/#invite=" + code
	}
	return Created{Link: address, Code: code, Info: info}, nil
}

func (s *Service) join(ctx context.Context, request Request) (string, error) {
	remote, err := s.remote(ctx, request.Link)
	if err != nil {
		return "", err
	}
	receipt := s.receipts.get(remote.link)
	info, endpoint, err := remote.preview(ctx, request.Password, receipt.nonce != "")
	if err != nil {
		return "", err
	}
	if remote.link.Version == 2 {
		if receipt.nonce == "" {
			s.receipts.remember(remote.link, info, time.Now())
			receipt = s.receipts.get(remote.link)
		}
		if receipt.info != info {
			return "", failed(errProof, remote.link.Channel, "verify", "response")
		}
	}
	req := syncthing.Request{ID: info.FolderID, DeviceID: remote.link.Issuer, Mode: info.Mode, Label: info.Label, Path: request.Path}
	ip := endpoint.ip()
	bindTailnet := endpoint.Pinned && isTailnet(ip) && endpoint.viaTailnet && s.tailnet.Bind != nil
	if bindTailnet && remote.capture != nil {
		ctx = remote.capture(ctx, ip)
	}
	var proof claim
	stage, reason := "destination", "busy"
	err = s.Local(ctx, func() error {
		if bindTailnet && s.tailnet.Verify != nil && !s.tailnet.Verify(ctx, ip) {
			stage, reason = "verify", "tailnet"
			return errNetwork
		}
		reason = "directory"
		if s.spaces != "" {
			var err error
			req.Path, err = s.manager.PrepareServiceSpace(ctx, request.Storage, request.Directory)
			if err != nil {
				return err
			}
		}
		if _, err := s.manager.CheckLinkDestination(ctx, req); err != nil {
			return err
		}
		stage, reason = "claim", "identity"
		device, pair, err := s.manager.InviteIdentity(ctx)
		if err != nil {
			return err
		}
		proof = claim{Token: remote.link.Token, Device: device, Certificate: pair.Certificate[0], Password: request.Password}
		if remote.link.Version == 2 {
			proof.Operation = "claim"
			proof.Receipt = receipt.nonce
			proof.Attempt = randomID()
		}
		return proof.sign(remote.link.Issuer, pair)
	})
	if err != nil {
		return "", failed(err, remote.link.Channel, stage, reason)
	}
	granted, err := remote.claim(ctx, endpoint, proof)
	if err != nil {
		return "", err
	}
	if granted != info {
		return "", failed(errProof, remote.link.Channel, "claim", "response")
	}
	var addresses []string
	if !bindTailnet && info.Port != 0 && remote.link.Channel != channelST {
		origin, _ := url.Parse(endpoint.Origin)
		addresses = []string{"tcp://" + net.JoinHostPort(origin.Hostname(), strconv.Itoa(int(info.Port))), "dynamic"}
	}
	stage, reason = "local_join", "busy"
	err = s.Local(ctx, func() error {
		if bindTailnet && s.tailnet.Verify != nil && !s.tailnet.Verify(ctx, ip) {
			reason = "tailnet"
			return errNetwork
		}
		reason = "registration"
		if s.receipts.get(remote.link).done {
			if err := s.checkGrant(ctx, info, req.DeviceID); err != nil {
				return err
			}
			stage, reason = "destination", "directory"
			_, err := s.manager.CheckLinkDestination(ctx, req)
			return err
		}
		now := s.now()
		for key, expires := range s.pending {
			if !expires.After(now) {
				delete(s.pending, key)
			}
		}
		token, _ := decodeToken(remote.link.Token)
		key := pendingBinding{token, req.DeviceID, proof.Device, req.ID}
		_, retry := s.pending[key]
		var added bool
		if retry {
			if err := s.checkGrant(ctx, info, req.DeviceID); err != nil {
				return err
			}
			// The local destination may have changed during the remote claim.
			if _, err := s.manager.CheckLinkDestination(ctx, req); err != nil {
				stage, reason = "destination", "directory"
				return err
			}
		} else {
			var err error
			added, err = s.manager.JoinLinkSpace(ctx, req, addresses)
			if err != nil {
				return err
			}
		}
		stage, reason = "bind", "binding"
		if !bindTailnet {
			if retry {
				return errBinding
			}
			s.receipts.complete(remote.link)
			return nil
		}
		if err := s.bindDevice(ctx, req.DeviceID, ip, added || retry); err != nil {
			s.pending[key] = info.Expires
			return err
		}
		delete(s.pending, key)
		s.receipts.complete(remote.link)
		return nil
	})
	if err != nil {
		if errors.Is(err, errExpired) {
			reason = "expired"
		}
		return "", failed(err, remote.link.Channel, stage, reason)
	}
	return info.FolderID, nil
}

func (s *Service) checkGrant(ctx context.Context, info Info, device string) error {
	active, err := s.manager.LinkShareActive(ctx, info.FolderID, device, info.Mode)
	if err != nil {
		return err
	}
	if !active {
		return errExpired
	}
	return nil
}

func (s *Service) bindDevice(ctx context.Context, device string, ip netip.Addr, owned bool) error {
	if !owned {
		return nil
	}
	// Only the route owner knows whether a pause or address was temporary.
	return s.tailnet.Bind(ctx, s.manager, device, ip, true)
}

func (s *Service) redeem(ctx context.Context, token [32]byte, action string, req claim, tailPeer netip.Addr) (Info, error) {
	return s.redeemVia(ctx, token, action, req, tailPeer, nil)
}

func (s *Service) redeemVia(ctx context.Context, token [32]byte, action string, req claim, tailPeer netip.Addr, bridge *syncthing.InviteBridge) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	invite := s.links[token]
	if invite == nil || !invite.info.Expires.After(s.now()) {
		return Info{}, errExpired
	}
	info := invite.info
	if invite.bridge != bridge || (info.Channel == channelST) != (bridge != nil) || info.Channel != "" && (info.Channel == channelTS) != tailPeer.IsValid() {
		return Info{}, errNetwork
	}
	if info.Channel != "" {
		if req.Operation != action || !validAttempt(req.Attempt) {
			return Info{}, errProof
		}
		if action == "inspect" && invite.claimant != "" {
			return Info{}, errUsed
		}
		if action != "inspect" && !validAttempt(req.Receipt) {
			return Info{}, errProof
		}
		if action == "resume" {
			peer, err := req.verify(invite.issuer)
			if err != nil {
				return Info{}, err
			}
			if invite.claimant != "" && (invite.claimant != peer || invite.receipt != req.Receipt) {
				return Info{}, errUsed
			}
		}
		if !validPassword(req.Password) {
			return Info{}, errPassword
		}
	}
	if tailPeer.IsValid() && s.tailnet.SyncPort != 0 {
		info.Port = s.tailnet.SyncPort
	}
	if action == "inspect" || action == "resume" {
		if target := invite.target; target != nil {
			err := s.Local(ctx, func() error {
				if !isTailnet(tailPeer) || s.tailnet.Verify == nil || !s.tailnet.Verify(ctx, tailPeer) || !target.verify(ctx, tailPeer, target.device) {
					return errProof
				}
				return nil
			})
			if err != nil {
				return Info{}, err
			}
		}
		if req.Password != "" || len(invite.password) > 0 {
			if err := invite.checkPassword(req.Password, req.Attempt); err != nil {
				if errors.Is(err, errLimited) {
					delete(s.links, token)
				}
				return Info{}, err
			}
		}
		if info.Channel != "" {
			err := s.Local(ctx, func() error {
				if bridge != nil && bridge.Retired() {
					return errExpired
				}
				issuer, _, err := s.manager.InviteIdentity(ctx)
				if err != nil {
					return errNetwork
				}
				if issuer != invite.issuer {
					return errExpired
				}
				space, _, err := s.manager.InviteSpace(ctx, info.FolderID)
				if err != nil || space.Label != info.Label || info.Mode == "sendreceive" && space.Mode != info.Mode {
					return errExpired
				}
				if invite.claimant != "" {
					return s.checkGrant(ctx, info, invite.claimant)
				}
				return nil
			})
			if err != nil {
				return Info{}, err
			}
		}
		if !info.Expires.After(s.now()) {
			return Info{}, errExpired
		}
		return info, nil
	}
	granted, err := s.grant(ctx, invite, info, req, tailPeer)
	if errors.Is(err, errExpired) || errors.Is(err, errLimited) {
		delete(s.links, token)
	}
	return granted, err
}

// Ordinary links keep a record under s.mu. Directed invitations only keep it
// for the authenticated stream and never expose a reusable link or token.
func (s *Service) grant(ctx context.Context, invite *record, info Info, req claim, tailPeer netip.Addr) (Info, error) {
	device, err := req.verify(invite.issuer)
	if err != nil {
		return Info{}, err
	}
	if invite.claimant != "" && (invite.claimant != device || invite.receipt != req.Receipt) {
		return Info{}, errUsed
	}
	if err := invite.checkPassword(req.Password, req.Attempt); err != nil {
		return Info{}, err
	}
	err = s.Local(ctx, func() error {
		if !invite.info.Expires.After(s.now()) || invite.bridge != nil && invite.bridge.Retired() {
			return errExpired
		}
		current, _, err := s.manager.InviteIdentity(ctx)
		if err != nil {
			return err
		}
		if current != invite.issuer {
			return errExpired
		}
		if tailPeer.IsValid() && s.tailnet.Verify != nil && !s.tailnet.Verify(ctx, tailPeer) {
			return errNetwork
		}
		if target := invite.target; target != nil && (device != target.device || !isTailnet(tailPeer) || s.tailnet.Verify == nil || !target.verify(ctx, tailPeer, device)) {
			return errProof
		}
		// A successful sender may still be answering a receiver's retry.
		// Recheck the grant under the same gate as stop-sharing and removal.
		if invite.complete || invite.added {
			if err := s.checkGrant(ctx, info, device); err != nil {
				return err
			}
			if invite.complete {
				return nil
			}
			if !tailPeer.IsValid() || s.tailnet.Bind == nil {
				return errBinding
			}
		} else {
			invite.added, err = s.manager.AuthorizeLinkInvite(ctx, info.FolderID, device, info.Mode)
			if err != nil {
				return err
			}
			invite.claimant = device
			invite.receipt = req.Receipt
		}
		if tailPeer.IsValid() && s.tailnet.Bind != nil {
			return s.bindDevice(ctx, device, tailPeer, invite.added)
		}
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	invite.complete = true
	return info, nil
}

// Count each failed user submission once, including when the same request
// is retried over another endpoint. A failed attempt ID can never be reused
// to test another PIN. Correct previews do not reset the counter.
func (invite *record) checkPassword(password, attempt string) error {
	if len(invite.password) == 0 {
		return nil
	}
	if invite.failures >= len(invite.attempts) {
		return errLimited
	}
	if !validPassword(password) {
		return errPassword
	}
	for _, id := range invite.attempts {
		if id != "" && id == attempt {
			return errPassword
		}
	}
	digest, err := passwordHash(password, invite.salt)
	if err != nil {
		return errProof
	}
	if subtle.ConstantTimeCompare(digest, invite.password) == 1 {
		return nil
	}
	invite.attempts[invite.failures] = attempt
	invite.failures++
	if invite.failures == len(invite.attempts) {
		return errLimited
	}
	return errPassword
}
