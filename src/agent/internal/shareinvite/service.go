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
	lifetime = 15 * time.Minute
	maxLinks = 64
	maxCode  = 8192
	prefix   = "synccat://join/"
)

var (
	errExpired  = errors.New("邀请已失效，请让发送方重新复制链接。")
	errPassword = errors.New("邀请口令不正确。")
	errUsed     = errors.New("此邀请已被另一台设备使用。")
	errLimited  = errors.New("口令尝试次数过多，请稍后再试。")
	errNetwork  = errors.New("暂时无法连接发送方，请确认对方在线和邀请网络可达。")
	errProof    = errors.New("无法核验邀请设备的身份。")
	errBinding  = errors.New("空间已登记，请在 Tailnet 可用后重试绑定。")
)

type Info struct {
	FolderID string    `json:"folderId"`
	Label    string    `json:"label"`
	Mode     string    `json:"mode"`
	Password bool      `json:"requiresPassword"`
	Expires  time.Time `json:"expiresAt"`
	Port     uint16    `json:"syncPort,omitempty"`
}

type Created struct {
	Link string `json:"link"`
	Code string `json:"code"`
	Info
}

type Request struct {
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
	target    *audience
	issuer    string
	info      Info
	salt      []byte
	password  []byte
	claimant  string
	complete  bool
	added     bool
	failures  int
	lockUntil time.Time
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
	peers   *peerHub
	manager *syncthing.Manager
	gate    chan struct{}
	origin  string
	spaces  string
	tailnet Tailnet
	pending map[pendingBinding]time.Time // protected by the local manager gate

	mu    sync.Mutex
	links map[[32]byte]*record
	now   func() time.Time

	wireMu     sync.Mutex
	wire       *http.Server
	tailWire   *http.Server
	nativePort string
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
	switch request.Action {
	case "create":
		return s.create(ctx, request)
	case "revoke":
		s.mu.Lock()
		defer s.mu.Unlock()
		for token, invite := range s.links {
			if invite.info.FolderID == request.FolderID && invite.claimant == "" {
				delete(s.links, token)
			}
		}
		return nil, nil
	case "inspect":
		remote, err := s.remote(ctx, request.Link)
		if err != nil {
			return nil, err
		}
		info, _, err := remote.call(ctx, "inspect", claim{Password: request.Password})
		return info, err
	case "join":
		return s.join(ctx, request)
	default:
		return nil, errors.New("未知的链接邀请操作。")
	}
}

func passwordHash(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 100000, 32)
}

func validPassword(password string) bool {
	if len(password) < 4 || len(password) > 12 {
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
	var salt, password []byte
	if request.Password != "" {
		if !validPassword(request.Password) {
			return Created{}, errors.New("邀请口令须为 4 至 12 位数字。")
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
	var packet link
	var info Info
	err := s.Local(ctx, func() error {
		device, pair, err := s.manager.InviteIdentity(ctx)
		if err != nil {
			return err
		}
		space, port, err := s.manager.InviteSpace(ctx, request.FolderID)
		if err != nil {
			return err
		}
		var endpoints []endpoint
		if target == nil {
			endpoints, err = s.endpoints(ctx, pair)
			if err != nil {
				return err
			}
		} else {
			// A targeted offer must use an existing pinned Tailnet endpoint.
			// Do not open the legacy LAN listener even as a fallback.
			if !target.endpoint.Pinned || !target.endpoint.valid() || !isTailnet(target.endpoint.ip()) {
				return errNetwork
			}
			endpoints = []endpoint{target.endpoint}
		}
		packet = link{Version: 1, Issuer: device, Endpoints: endpoints}
		mode := request.Mode
		if space.Mode != "sendreceive" {
			mode = "receiveonly"
		}
		info = Info{FolderID: space.ID, Label: space.Label, Mode: mode, Password: password != nil,
			Expires: s.now().Add(lifetime).UTC(), Port: port}
		return nil
	})
	if err != nil {
		return Created{}, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Created{}, err
	}
	packet.Token = base64.RawURLEncoding.EncodeToString(secret)
	data, err := json.Marshal(packet)
	if err != nil {
		return Created{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, prior := range s.links {
		if !prior.info.Expires.After(s.now()) || prior.info.FolderID == info.FolderID && prior.claimant == "" {
			delete(s.links, token)
		}
	}
	if len(s.links) >= maxLinks {
		return Created{}, errors.New("有效邀请较多，请等待旧邀请过期后重试。")
	}
	s.links[sha256.Sum256(secret)] = &record{target: target, issuer: packet.Issuer, info: info, salt: salt, password: password}
	address := prefix + code
	if s.origin != "" {
		address = s.origin + "/#invite=" + code
	}
	return Created{Link: address, Code: code, Info: info}, nil
}

func (s *Service) join(ctx context.Context, request Request) (string, error) {
	remote, err := s.remote(ctx, request.Link)
	if err != nil {
		return "", err
	}
	info, endpoint, err := remote.call(ctx, "inspect", claim{})
	if err != nil {
		return "", err
	}
	req := syncthing.Request{ID: info.FolderID, DeviceID: remote.link.Issuer, Mode: info.Mode, Label: info.Label, Path: request.Path}
	ip := endpoint.ip()
	bindTailnet := endpoint.Pinned && isTailnet(ip) && endpoint.viaTailnet && s.tailnet.Bind != nil
	if bindTailnet && remote.capture != nil {
		ctx = remote.capture(ctx, ip)
	}
	var proof claim
	err = s.Local(ctx, func() error {
		if bindTailnet && s.tailnet.Verify != nil && !s.tailnet.Verify(ctx, ip) {
			return errNetwork
		}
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
		device, pair, err := s.manager.InviteIdentity(ctx)
		if err != nil {
			return err
		}
		proof = claim{Token: remote.link.Token, Device: device, Certificate: pair.Certificate[0], Password: request.Password}
		return proof.sign(remote.link.Issuer, pair)
	})
	if err != nil {
		return "", err
	}
	granted, err := remote.claim(ctx, endpoint, proof)
	if err != nil {
		return "", err
	}
	if granted != info {
		return "", errProof
	}
	var addresses []string
	if !bindTailnet && info.Port != 0 {
		origin, _ := url.Parse(endpoint.Origin)
		addresses = []string{"tcp://" + net.JoinHostPort(origin.Hostname(), strconv.Itoa(int(info.Port))), "dynamic"}
	}
	err = s.Local(ctx, func() error {
		if bindTailnet && s.tailnet.Verify != nil && !s.tailnet.Verify(ctx, ip) {
			return errNetwork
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
				return err
			}
		} else {
			var err error
			added, err = s.manager.JoinLinkSpace(ctx, req, addresses)
			if err != nil {
				return err
			}
		}
		if !bindTailnet {
			if retry {
				return errBinding
			}
			return nil
		}
		if err := s.bindDevice(ctx, req.DeviceID, ip, added || retry); err != nil {
			s.pending[key] = info.Expires
			return err
		}
		delete(s.pending, key)
		return nil
	})
	if err != nil {
		return "", err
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
	s.mu.Lock()
	defer s.mu.Unlock()
	invite := s.links[token]
	if invite == nil || !invite.info.Expires.After(s.now()) {
		return Info{}, errExpired
	}
	info := invite.info
	if tailPeer.IsValid() && s.tailnet.SyncPort != 0 {
		info.Port = s.tailnet.SyncPort
	}
	if action == "inspect" {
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
		if req.Password != "" {
			if err := invite.checkPassword(req.Password, s.now()); err != nil {
				return Info{}, err
			}
		}
		return info, nil
	}
	granted, err := s.grant(ctx, invite, info, req, tailPeer)
	if errors.Is(err, errExpired) {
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
	if invite.claimant != "" && invite.claimant != device {
		return Info{}, errUsed
	}
	if !invite.complete {
		if err := invite.checkPassword(req.Password, s.now()); err != nil {
			return Info{}, err
		}
	}
	err = s.Local(ctx, func() error {
		if !invite.info.Expires.After(s.now()) {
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
			invite.claimant = device
			invite.added, err = s.manager.AuthorizeLinkInvite(ctx, info.FolderID, device, info.Mode)
			if err != nil {
				return err
			}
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

func (invite *record) checkPassword(password string, now time.Time) error {
	if len(invite.password) == 0 {
		return nil
	}
	if invite.lockUntil.After(now) {
		return errLimited
	}
	if !validPassword(password) {
		password = ""
	}
	digest, err := passwordHash(password, invite.salt)
	if err != nil || subtle.ConstantTimeCompare(digest, invite.password) != 1 {
		invite.failures++
		if invite.failures >= 5 {
			invite.failures = 0
			invite.lockUntil = now.Add(time.Minute)
		}
		return errPassword
	}
	invite.failures = 0
	return nil
}
