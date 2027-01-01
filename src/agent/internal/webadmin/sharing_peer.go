package webadmin

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"time"

	"synccat/agent/internal/sharing"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
	"synccat/agent/internal/tunnel"
)

const sharingPeerName = "sharing.synccat.invalid"
const sharingPeerOrigin = "https://" + sharingPeerName
const sharingPeerPort = "17682"
const spaceHeader = "X-SyncCat-Space"
const sessionHeader = "X-SyncCat-Session"

// The web admin session never travels over the network. Scope the in-memory
// unlock to one TLS-authenticated device, one space and one sidecar lifetime.
func (h *SharingHost) peerAdmin(peer, nonce string, q SharingRequest) (string, error) {
	if len(nonce) != 43 {
		return "", sharing.ErrDenied
	}
	key := ownerKey(peer + "\x00" + q.Space + "\x00" + nonce)
	h.remoteMu.Lock()
	defer h.remoteMu.Unlock()
	a := h.credentials
	for id, session := range h.remote {
		if !a.verified(session) {
			a.logout(session)
			delete(h.remote, id)
		}
	}
	previous := h.remote[key]
	if q.Op == "logout" || q.Op == "login" {
		a.logout(previous)
		delete(h.remote, key)
		if q.Op == "logout" {
			h.store.AuditControl(q.Space, "logout", true)
			return "", nil
		}
		if len(h.remote) >= 64 || len(q.AdminPassword) > 4096 || len(q.Username) > 256 {
			return "", sharing.ErrDenied
		}
		session, _, e := a.authenticate(q.Username, q.AdminPassword, true)
		h.store.AuditControl(q.Space, "login", e == nil)
		if e != nil {
			a.logout(session)
			return "", e
		}
		h.remote[key] = session
	}
	if h.remote[key] != "" {
		return "peer:" + key, nil
	}
	return "", nil
}

func peerCert(ctx context.Context, c *Console, space string, view *tailnet.IdentityNetwork, addr netip.Addr, raw []byte) (string, bool) {
	var device string
	e := c.sharingGate(ctx, func(check context.Context) error {
		devices, e := c.Manager.PairedDevices(check)
		if e != nil {
			return sharing.ErrDenied
		}
		fingerprint := syncthing.DeviceFingerprint(raw)
		for _, p := range devices {
			if !p.Paused && fingerprint.Matches(p.ID) {
				device = p.ID
				break
			}
		}
		if device == "" || !c.Manager.SharingMember(check, space, device) {
			return sharing.ErrDenied
		}
		if view != nil {
			// The listener survives peer changes. Resolve addresses and device
			// bindings against the current netmap on every request.
			live, e := c.Tailnet.IdentityNetwork(check)
			if e != nil || live == nil || !view.SameNode(live) || !c.Tailnet.VerifySession(check, live, live.NodeForIP(addr), device, addr, false) {
				return sharing.ErrDenied
			}
		} else if !addr.IsPrivate() {
			return sharing.ErrDenied
		}
		return nil
	})
	return device, e == nil
}
func (h *SharingHost) peerHandler(view *tailnet.IdentityNetwork) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 || r.TLS.ServerName != sharingPeerName || r.Host != sharingPeerName || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		remote, e := netip.ParseAddrPort(r.RemoteAddr)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		addr := remote.Addr().Unmap()
		decoded, e := base64.RawURLEncoding.DecodeString(r.Header.Get(spaceHeader))
		if e != nil || len(decoded) == 0 || len(decoded) > 256 {
			http.NotFound(w, r)
			return
		}
		space := string(decoded)
		cert := r.TLS.PeerCertificates[0].Raw
		peer, ok := peerCert(r.Context(), h.console, space, view, addr, cert)
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/sharing/v1/files":
			h.store.DeviceFiles(w, r, space, func(ctx context.Context) bool {
				id, verified := peerCert(ctx, h.console, space, view, addr, cert)
				return verified && id == peer
			})
		case "/sharing/v1/control":
			if r.Method != "POST" {
				http.NotFound(w, r)
				return
			}
			q, ok := readSharing(w, r)
			if !ok {
				return
			}
			if q.Space != space {
				http.NotFound(w, r)
				return
			}
			owner, e := h.peerAdmin(peer, r.Header.Get(sessionHeader), q)
			if e != nil {
				consoleError(w, 403, e)
				return
			}
			if q.Op == "login" || q.Op == "logout" {
				q.Command = sharing.Command{Space: space, Op: "status"}
			}
			if q.Op != "status" && owner == "" {
				consoleError(w, 428, sharing.ErrVerify)
				return
			}
			result, e := h.handle(r.Context(), q, owner, tunnel.DesktopCallback)
			sharingResponse(w, result, e)
		default:
			http.NotFound(w, r)
		}
	})
}

func (h *SharingHost) servePrivate(ctx context.Context, l net.Listener, view *tailnet.IdentityNetwork) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true, NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if hello.ServerName != sharingPeerName {
				return nil, sharing.ErrDenied
			}
			var pair tls.Certificate
			e := h.console.sharingGate(hello.Context(), func(check context.Context) error {
				var err error
				_, pair, err = h.console.Manager.InviteIdentity(check)
				return err
			})
			return &pair, e
		},
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 || state.NegotiatedProtocol != "http/1.1" {
				return sharing.ErrDenied
			}
			fingerprint := syncthing.DeviceFingerprint(state.PeerCertificates[0].Raw)
			return h.console.sharingGate(ctx, func(check context.Context) error {
				peers, e := h.console.Manager.PairedDevices(check)
				if e == nil {
					for _, p := range peers {
						if !p.Paused && fingerprint.Matches(p.ID) {
							return nil
						}
					}
				}
				return sharing.ErrDenied
			})
		},
	}
	srv := &http.Server{Handler: h.peerHandler(view), BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 10 * time.Minute, WriteTimeout: 10 * time.Minute, IdleTimeout: 12 * time.Second,
		MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	_ = srv.Serve(tls.NewListener(l, cfg))
	_ = srv.Close()
}
func (h *SharingHost) servePeers(ctx context.Context) {
	var group sync.WaitGroup
	defer group.Wait()
	if os.Getenv("SYNCCAT_SHARING_LAN") == "1" {
		group.Go(func() {
			for ctx.Err() == nil {
				l, e := net.Listen("tcp4", ":"+sharingPeerPort)
				if e == nil {
					h.servePrivate(ctx, l, nil)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
				}
			}
		})
	}
	c := h.console
	if c.Tailnet == nil {
		return
	}
	var active *tailnet.IdentityNetwork
	var cancel context.CancelFunc
	var stopped chan struct{}
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	for ctx.Err() == nil {
		var view *tailnet.IdentityNetwork
		_ = c.sharingGate(ctx, func(check context.Context) error { view, _ = c.Tailnet.IdentityNetwork(check); return nil })
		if cancel != nil {
			select {
			case <-stopped:
				cancel()
				active, cancel = nil, nil
			default:
			}
		}
		if cancel != nil && !active.SameNode(view) {
			cancel()
			<-stopped
			active, cancel = nil, nil
		}
		if view != nil && active == nil {
			if l, e := view.ListenSharing(); e == nil {
				running, stop := context.WithCancel(ctx)
				cancel = stop
				active = view
				done := make(chan struct{})
				stopped = done
				group.Go(func() {
					defer close(done)
					defer stop()
					h.servePrivate(running, l, view)
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

// The dialer is restricted to the selected, unpaused space member. Peer
// identity is pinned before the HTTP transport may send any request bytes.
var errSharingOffline = errors.New("暂时无法连接托管节点，请核对空间、组网和设备在线状态。")

func (c *Console) peerTransport(ctx context.Context, space, device string) (*http.Transport, string, error) {
	var cert tls.Certificate
	var view *tailnet.IdentityNetwork
	var node string
	var lan netip.Addr
	e := c.sharingGate(ctx, func(check context.Context) error {
		if !c.Manager.SharingMember(check, space, device) {
			return sharing.ErrDenied
		}
		var err error
		_, cert, err = c.Manager.InviteIdentity(check)
		if err != nil {
			return errSharingOffline
		}
		if c.Tailnet != nil {
			view, _ = c.Tailnet.IdentityNetwork(check)
			if view != nil {
				node, _ = c.Tailnet.IdentityTarget(view, device)
			}
		}
		if node == "" {
			lan = c.Manager.SharingLAN(check, device)
		}
		return nil
	})
	if e != nil {
		return nil, "", e
	}
	if node == "" && !lan.IsValid() {
		return nil, "", errSharingOffline
	}
	route := "tailnet"
	if node == "" {
		route = "lan"
	}
	return &http.Transport{
		DisableCompression: true, IdleConnTimeout: 8 * time.Second, MaxIdleConnsPerHost: 1,
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != sharingPeerName+":443" {
				return nil, sharing.ErrDenied
			}
			connect, stop := context.WithTimeout(ctx, 8*time.Second)
			defer stop()
			var raw net.Conn
			var e error
			if node != "" {
				raw, e = view.DialSharing(connect, node)
			} else {
				var dial net.Dialer
				raw, e = dial.DialContext(connect, "tcp", net.JoinHostPort(lan.String(), sharingPeerPort))
			}
			if e != nil {
				return nil, errSharingOffline
			}
			return c.sharingTLS(connect, raw, cert, space, device, view, node)
		},
	}, route, nil
}

// Verify the paired certificate and live space membership before sending
// any HTTP headers, independent of which private path carried the socket.
func (c *Console) sharingTLS(connect context.Context, raw net.Conn, cert tls.Certificate, space, device string, view *tailnet.IdentityNetwork, node string) (net.Conn, error) {
	conn := tls.Client(raw, &tls.Config{Certificates: []tls.Certificate{cert}, ServerName: sharingPeerName, MinVersion: tls.VersionTLS13,
		NextProtos: []string{"http/1.1"}, SessionTicketsDisabled: true,
		// Syncthing's paired Device ID pins the exact self-signed leaf.
		InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 || state.NegotiatedProtocol != "http/1.1" || !syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, device) {
				return sharing.ErrDenied
			}
			return c.sharingGate(connect, func(check context.Context) error {
				if !c.Manager.SharingMember(check, space, device) {
					return sharing.ErrDenied
				}
				if node != "" {
					addr, e := netip.ParseAddrPort(raw.RemoteAddr().String())
					if e != nil || !c.Tailnet.VerifySession(check, view, node, device, addr.Addr().Unmap(), false) {
						return sharing.ErrDenied
					}
				}
				return nil
			})
		},
	})
	if conn.HandshakeContext(connect) != nil {
		raw.Close()
		return nil, errSharingOffline
	}
	return conn, nil
}
