package shareinvite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"

	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

func TestPeerFramesAndLimits(t *testing.T) {
	var r Request
	if err := json.Unmarshal([]byte(`{"action":"peer_probe","path":"tailnet","maxMiB":32,"seconds":8,"direction":"both","consent":true}`), &r); err != nil || r.Path != "" || r.ProbePath != "tailnet" || !r.Consent || r.probeLimits != (probeLimits{"both", 32, 8}) {
		t.Fatalf("IPC contract: %+v %v", r, err)
	}
	for _, bad := range []probeLimits{{"both", 32, 9}, {"upload", 33, 3}, {"download", 1, 0}, {"other", 1, 1}, {"both", 0, 4}} {
		if bad.within(r.probeLimits) {
			t.Fatalf("expanded: %+v", bad)
		}
	}
	if (probeLimits{"download", 1, 1}).within(probeLimits{"upload", 2, 2}) {
		t.Fatal("changed direction")
	}
	for _, data := range []string{`{"id":"x","extra":1}`, `{"id":"x","id":"y"}`, `{"ID":"x"}`, `{"id":"x"}{}`} {
		if readFrame(bytes.NewReader(append([]byte{0, byte(len(data))}, data...)), &peerAck{}) == nil {
			t.Fatal("invalid peer frame accepted")
		}
	}
	var buf bytes.Buffer
	if writeFrame(&buf, peerAck{"s"}) != nil {
		t.Fatal("write")
	}
	buf.WriteString("payload")
	var ack peerAck
	if readFrame(&buf, &ack) != nil || ack.ID != "s" || buf.String() != "payload" {
		t.Fatal("binary prefix lost")
	}
}

type sessionListener struct {
	net.Listener
	remote string
}

func (l sessionListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return inviteConn{conn, l.remote}, nil
}

// Only tsnet, login state and routing callbacks are substituted. The two
// services use actual loopback TCP, engine certificates and the product
// handshake, signed grant, engine REST, in-memory payload and report.
func TestPeerSessionRoundTrip(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires pinned Syncthing")
	}
	ctx := t.Context()
	a, from := inviteNode(t, binary, "127.0.0.1")
	b, to := inviteNode(t, binary, "127.0.0.1")
	src, dst := t.TempDir(), t.TempDir()
	added, err := a.Action(ctx, syncthing.Request{Action: "add_space", Path: src})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	_, port, err := a.InviteSpace(ctx, folder)
	if err != nil {
		t.Fatal(err)
	}
	aID, _, _ := a.InviteIdentity(ctx)
	bID, _, _ := b.InviteIdentity(ctx)
	var boundA, boundB, revoked atomic.Bool
	from.tailnet.Bind = func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error {
		boundA.Store(true)
		return nil
	}
	to.tailnet.Bind = func(ctx context.Context, m *syncthing.Manager, device string, _ netip.Addr, _ bool) error {
		boundB.Store(true)
		return m.WritePeerRouting(ctx, device, []string{"tcp://127.0.0.1:" + strconv.Itoa(int(port))}, nil)
	}
	listen := func() net.Listener {
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	// Close each hub before listeners and engines are cleaned up.
	left, right := listen(), listen()
	start := func(s *Service, local, remote, remoteIP, device string, bound *atomic.Bool, ln, other net.Listener) {
		ip := netip.MustParseAddr(remoteIP)
		observeInviteGeneration(s, remoteIP)
		view := &tailnet.IdentityNetwork{Self: local, Tailnet: "test", Peers: []tailnet.IdentityPeer{{Node: remote, Name: remote, Online: true, Addresses: []netip.Addr{ip}}}}
		s.startPeers(ctx, peerNetwork{
			view:   func(context.Context) (*tailnet.IdentityNetwork, error) { return view, nil },
			listen: func(*tailnet.IdentityNetwork) (net.Listener, error) { return sessionListener{ln, remoteIP}, nil },
			dial: func(_ *tailnet.IdentityNetwork, ctx context.Context, node string) (net.Conn, error) {
				if node != remote {
					return nil, errProof
				}
				raw, e := (&net.Dialer{}).DialContext(ctx, "tcp4", other.Addr().String())
				if e != nil {
					return nil, e
				}
				return inviteConn{raw, remoteIP}, nil
			},
			targets: func(context.Context) ([]peerTarget, error) {
				if bound.Load() {
					return nil, nil
				}
				return []peerTarget{{remote, remote}}, nil
			},
			bound: func(_ *tailnet.IdentityNetwork, id string) (string, bool) {
				return remote, id == device && bound.Load()
			},
			verify: func(_ context.Context, v *tailnet.IdentityNetwork, node, id string, peer netip.Addr, owned bool) bool {
				return v == view && node == remote && peer == ip && id == device && !revoked.Load() && (owned || bound.Load())
			},
			lan: func(context.Context, *syncthing.Manager, string) (netip.Addr, netip.Addr, bool) {
				return netip.Addr{}, netip.Addr{}, false
			},
		})
		waitFor(t, "listener", func() bool { var snap syncthing.Snapshot; s.DecoratePeers(&snap); return snap.PeerSessions })
	}
	start(from, "A", "B", "100.64.0.2", bID, &boundA, left, right)
	start(to, "B", "A", "100.64.0.1", aID, &boundB, right, left)
	defer from.Close()
	defer to.Close()
	do := func(s *Service, r Request) peerItem {
		t.Helper()
		got, e := s.Command(ctx, r)
		if e != nil {
			t.Fatalf("%s: %v", r.Action, e)
		}
		return got.(peerItem)
	}
	find := func(s *Service, id, state string) peerItem {
		t.Helper()
		var result peerItem
		waitFor(t, state, func() bool {
			data, e := s.Command(ctx, Request{Action: "peer_status"})
			if e != nil {
				t.Fatal(e)
			}
			for _, item := range data.(peerStatus).Sessions {
				if item.SessionID == id {
					if item.State == state {
						result = item
						return true
					}
					if !activeState(item.State) {
						t.Fatalf("want %s got %s %s", state, item.State, item.Message)
					}
				}
			}
			return false
		})
		return result
	}
	reject := func(s *Service, r Request) {
		t.Helper()
		if _, e := s.Command(ctx, r); e == nil {
			t.Fatalf("unexpected success: %s", r.Action)
		}
	}
	invite := Request{Action: "peer_invite", FolderID: folder, Mode: "sendreceive", PeerFields: PeerFields{Node: "B"}}
	probe := Request{Action: "peer_probe", PeerFields: PeerFields{DeviceID: bID, ProbePath: "tailnet", Consent: true, probeLimits: probeLimits{"both", 8, 4}}}
	reject(from, probe)
	session := do(from, invite)
	in := find(to, session.SessionID, "waiting")
	if !in.Incoming || in.DeviceID != aID || in.FolderID != folder {
		t.Fatal("wrong target")
	}
	cancelRequest := Request{Action: "peer_cancel", PeerFields: PeerFields{SessionID: in.SessionID}}
	do(from, cancelRequest)
	find(to, in.SessionID, "cancelled")
	join := Request{Action: "peer_join", Path: dst, PeerFields: PeerFields{SessionID: in.SessionID, Pair: true, Share: true}}
	reject(to, join)
	in = do(from, invite)
	revoked.Store(true)
	join.SessionID = in.SessionID
	reject(to, join)
	find(to, in.SessionID, "failed")
	waitFor(t, "revocation", func() bool {
		from.peers.mu.Lock()
		defer from.peers.mu.Unlock()
		return !activeState(from.peers.items[in.SessionID].item.State)
	})
	revoked.Store(false)
	in = do(from, invite)
	join.SessionID = in.SessionID
	join.Share = false
	reject(to, join)
	join.Share = true
	if err := os.WriteFile(filepath.Join(dst, "keep"), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	reject(to, join)
	if boundA.Load() || boundB.Load() {
		t.Fatal("premature grant")
	}
	if err := os.Remove(filepath.Join(dst, "keep")); err != nil {
		t.Fatal(err)
	}
	do(to, join)
	reject(to, join)
	find(from, in.SessionID, "complete")
	find(to, in.SessionID, "complete")
	if !boundA.Load() || !boundB.Load() || from.wire != nil || to.wire != nil {
		t.Fatal("unexpected listener or binding")
	}
	passFile(t, ctx, src, dst, "directed.txt", func() {
		if err := from.Local(ctx, func() error { _, e := a.Action(ctx, syncthing.Request{Action: "scan", ID: folder}); return e }); err != nil {
			t.Fatal(err)
		}
	})
	t.Log("directed invitation confirmed on both engines, file delivered")
	before, _ := os.ReadDir(dst)
	probe.ProbePath = "lan-tcp"
	if _, err = from.Command(ctx, probe); !errors.Is(err, errSessionLAN) {
		t.Fatal(err)
	}
	probe.ProbePath = "tailnet"
	in = do(from, probe)
	cancelRequest.SessionID = in.SessionID
	do(to, cancelRequest)
	find(from, in.SessionID, "cancelled")
	in = do(from, probe)
	reject(from, probe)
	allow := Request{Action: "peer_allow", PeerFields: PeerFields{SessionID: in.SessionID, probeLimits: probeLimits{"both", 2, 2}}}
	reject(to, allow)
	allow.Consent = true
	allow.MaxMiB = 32
	reject(to, allow)
	allow.MaxMiB = 2
	do(to, allow)
	first := find(from, in.SessionID, "complete")
	second := find(to, in.SessionID, "complete")
	report := first.Report
	if report == nil || !reflect.DeepEqual(report, second.Report) || report.Upload == nil || report.Download == nil || report.Upload.Bytes != 2<<20 || report.Download.Bytes != 2<<20 || report.Path != "tailnet" {
		t.Fatalf("inconsistent measurements %+v %+v", report, second.Report)
	}
	t.Logf("confirmed %d/%d bytes on both ends", report.Upload.Bytes, report.Download.Bytes)
	after, _ := os.ReadDir(dst)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("probe modified the shared directory")
	}
	do(to, Request{Action: "peer_dismiss", PeerFields: allow.PeerFields})
	reject(to, allow)
	trayPause := func(paused bool) {
		t.Helper()
		if err := from.Local(ctx, func() error {
			_, err := a.Action(ctx, syncthing.Request{Action: "set_transfer_paused", Paused: &paused})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	trayPause(true)
	reject(from, probe)
	trayPause(false)
	in = do(from, probe)
	to.peers.revoke(aID)
	allow.SessionID = in.SessionID
	reject(to, allow)
	find(to, in.SessionID, "failed")
	find(from, in.SessionID, "cancelled")
	in = do(from, probe)
	if err := to.Local(ctx, func() error {
		addresses, _, e := b.PeerRouting(ctx, aID)
		if e != nil {
			return e
		}
		paused := true
		return b.WritePeerRouting(ctx, aID, addresses, &paused)
	}); err != nil {
		t.Fatal(err)
	}
	allow.SessionID = in.SessionID
	reject(to, allow)
	find(to, in.SessionID, "failed")
	find(from, in.SessionID, "cancelled")
	reject(from, probe)
}
