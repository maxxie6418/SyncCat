package tailnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"synccat/agent/internal/network"
	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

// Keep the node instance inert. Only the local tsnet status and WhoIs calls
// go through the actual client API, with an in-memory transport.
type sessionFixture struct {
	*identityFixture
	who     *tailcfg.Node
	profile *tailcfg.UserProfile
}

func (f *sessionFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	var result any
	switch r.URL.Path {
	case "/localapi/v0/status":
		result = f.status
	case "/localapi/v0/whois":
		if r.URL.Query().Get("addr") != f.peer.TailscaleIPs[0].String() {
			return nil, errSession
		}
		result = apitype.WhoIsResponse{Node: f.who, UserProfile: f.profile}
	default:
		return nil, errSession
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
}

func sessionTestNode(t *testing.T) *sessionFixture {
	t.Helper()
	f := &sessionFixture{identityFixture: newIdentityFixture(t)}
	f.client = &local.Client{OmitAuth: true, Transport: f}
	f.status.User = map[tailcfg.UserID]tailcfg.UserProfile{1: {ID: 1}, 2: {ID: 2}}
	f.status.Self.UserID, f.peer.UserID = 1, 1
	f.status.Self.NodeID, f.peer.NodeID = 101, 202
	f.status.Self.PublicKey, f.peer.PublicKey = key.NewNode().Public(), key.NewNode().Public()
	f.who = &tailcfg.Node{StableID: f.peer.ID, User: f.peer.UserID, ID: f.peer.NodeID, Key: f.peer.PublicKey}
	f.profile = &tailcfg.UserProfile{ID: 1}
	return f
}

func (f *sessionFixture) bind(t *testing.T, device string) {
	t.Helper()
	err := f.saveBinding(device, &binding{Scope: nodeScope{Self: "local", Tailnet: "network"}, Node: "remote"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionPauseAndUnbind(t *testing.T) {
	f := sessionTestNode(t)
	f.bind(t, "device")
	view := f.view(t)
	var revoked []string
	f.OnSessionRevoked(func(device string) { revoked = append(revoked, device) })
	if err := f.PreserveUserPause("device"); err != nil {
		t.Fatal(err)
	}
	if f.VerifySession(t.Context(), view, "remote", "device", f.peer.TailscaleIPs[0], false) {
		t.Fatal("session survived a user pause")
	}
	if err := f.saveBinding("device", nil); err != nil {
		t.Fatal(err)
	}
	if len(revoked) != 2 || revoked[0] != "device" || revoked[1] != "device" {
		t.Fatal("missing cancellation")
	}
}

func TestSessionGrantAndRetry(t *testing.T) {
	f := sessionTestNode(t)
	ctx := t.Context()
	view := f.view(t)
	addr := f.peer.TailscaleIPs[0]
	check := func(owned bool) bool { return f.VerifySession(ctx, view, "remote", "device", addr, owned) }
	if !check(true) || check(false) {
		t.Fatal("invitation consent confused with paired transfer")
	}
	if f.VerifySession(ctx, view, "remote", "device", netip.MustParseAddr("127.0.0.1"), true) ||
		f.VerifySession(ctx, view, "other", "device", addr, true) || f.VerifySession(ctx, view, "remote", "", addr, true) {
		t.Fatal("unrelated device or address accepted")
	}
	f.bind(t, "device")
	if !check(true) || !check(false) || f.VerifySession(ctx, view, "remote", "other-device", addr, true) {
		t.Fatal("failed lawful retry or accepted another device")
	}
	if err := f.saveBinding("device", nil); err != nil {
		t.Fatal(err)
	}
	f.bind(t, "device")
	if check(true) || check(false) {
		t.Fatal("quick rebind revived old grant")
	}
	view = f.view(t)
	if !check(false) {
		t.Fatal("fresh re-pair blocked")
	}
	f.autoBlocked = map[string]bool{"device": true}
	if check(true) || check(false) {
		t.Fatal("manual unbind ignored")
	}
}

func TestSessionInvalidation(t *testing.T) {
	for _, change := range []string{"local key", "local address", "remote key", "remote address", "self user", "peer user", "both users", "stale WhoIs", "no WhoIs", "offline", "expired", "generation", "tailnet", "blocked"} {
		t.Run(change, func(t *testing.T) {
			f := sessionTestNode(t)
			f.bind(t, "device")
			before := f.view(t)
			addr := f.peer.TailscaleIPs[0]
			past := time.Now().Add(-time.Minute)
			switch change {
			case "local key":
				f.status.Self.PublicKey = key.NewNode().Public()
			case "local address":
				f.status.TailscaleIPs = []netip.Addr{netip.MustParseAddr("100.64.0.3")}
			case "remote key":
				f.peer.PublicKey = key.NewNode().Public()
				f.who.Key = f.peer.PublicKey
			case "remote address":
				f.peer.TailscaleIPs[1] = netip.MustParseAddr("fd7a:115c:a1e0::9")
			case "self user":
				f.status.Self.UserID = 2
			case "peer user":
				f.peer.UserID = 2
				f.who.User = 2
				f.profile.ID = 2
			case "both users":
				f.status.Self.UserID = 2
				f.peer.UserID = 2
				f.who.User = 2
				f.profile.ID = 2
			case "stale WhoIs":
				f.who.StableID = "wrong"
			case "no WhoIs":
				f.who = nil
			case "offline":
				f.peer.Online = false
			case "expired":
				f.status.Self.KeyExpiry = &past
			case "generation":
				f.client = &local.Client{OmitAuth: true, Transport: f}
			case "tailnet":
				f.status.CurrentTailnet.StableID = "another"
			case "blocked":
				f.bindingError = errIdentity
			}
			for _, owned := range []bool{true, false} {
				if f.VerifySession(t.Context(), before, "remote", "device", addr, owned) {
					t.Fatal("old grant survived change")
				}
			}
		})
	}
}

func TestSessionAddressScope(t *testing.T) {
	f := sessionTestNode(t)
	v := f.view(t)
	addr := f.peer.TailscaleIPs[0]
	v.Peers[0].Addresses[0] = netip.MustParseAddr("203.0.113.1")
	if got, ok := v.sessionAddress("remote"); !ok || got != addr {
		t.Fatal("trusted a modified display address")
	}
	for _, node := range []string{"", v.Self, "100.64.0.2", "other"} {
		if _, err := v.DialSession(t.Context(), node); !errors.Is(err, errSession) {
			t.Fatal("dialed unsupported target")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := v.DialSession(ctx, "remote"); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if _, err := (*IdentityNetwork)(nil).ListenSessions(); !errors.Is(err, errSession) {
		t.Fatal("listener without snapshot")
	}
	f.peer.UserID = 2
	f.who.User = 2
	f.profile.ID = 2
	v = f.view(t)
	if _, ok := v.sessionAddress("remote"); ok {
		t.Fatal("unrelated unbound candidate")
	}
	f.bind(t, "device")
	v = f.view(t)
	if _, ok := v.sessionAddress("remote"); !ok || !f.VerifySession(t.Context(), v, "remote", "device", addr, false) || f.VerifySession(t.Context(), v, "remote", "device", addr, true) {
		t.Fatal("bound peer and owner-only invitation not distinguished")
	}
}

func TestSessionLANEvidence(t *testing.T) {
	local, peer := netip.MustParseAddr("192.168.15.10"), netip.MustParseAddr("192.168.15.11")
	for _, client := range []bool{false, true} {
		now := time.Now()
		s := network.RouteSample{Channel: "tcp", Started: now, Connected: true, PhysicalLocal: local, PhysicalPeer: peer, Bytes: 100}
		if client {
			s.LocalTCP = "192.168.15.11:22000"
		}
		mem := routeMemory{}
		mem.observe(s, now.Add(-10*time.Second))
		mem.observe(s, now.Add(-5*time.Second))
		if mem.matchesLAN(s, now) {
			t.Fatal("no traffic")
		}
		s.Bytes++
		mem.observe(s, now)
		if !mem.matchesLAN(s, now) || mem.verified != client {
			t.Fatal("missing physical evidence, or ephemeral port eligible for route pin")
		}
		for _, change := range []func(*network.RouteSample){
			func(v *network.RouteSample) { v.Paused = true },
			func(v *network.RouteSample) { v.Connected = false },
			func(v *network.RouteSample) { v.Started = time.Time{} },
			func(v *network.RouteSample) { v.PhysicalLocal = netip.MustParseAddr("192.168.15.20") },
			func(v *network.RouteSample) { v.PhysicalPeer = netip.MustParseAddr("192.168.15.25") },
			func(v *network.RouteSample) { v.Channel = "tailnet" },
			func(v *network.RouteSample) { v.Bytes-- },
		} {
			changed := s
			change(&changed)
			if mem.matchesLAN(changed, now) {
				t.Fatal("accepted changed physical connection")
			}
		}
		if mem.matchesLAN(s, now.Add(21*time.Second)) {
			t.Fatal("stale evidence")
		}
	}
}

type sessionRouteFixture struct {
	*routeEngineFixture
	s network.RouteSample
}

func (f *sessionRouteFixture) RouteSample(context.Context, string, string) (network.RouteSample, error) {
	return f.s, nil
}
func (f *sessionRouteFixture) LANSamples(context.Context, []string) (map[string]network.RouteSample, error) {
	return map[string]network.RouteSample{"peer": f.s}, nil
}

func TestSessionLANSelectedRoute(t *testing.T) {
	for _, client := range []bool{true, false} {
		m, route, native := strategyFixture(t, "lan-native", true)
		engine := &sessionRouteFixture{routeEngineFixture: route, s: network.RouteSample{
			Shared: true, Connected: true, Channel: "tcp", PhysicalLocal: netip.MustParseAddr("192.168.20.4"),
			PhysicalPeer: netip.MustParseAddr("192.168.20.5"), Started: time.Now(), Bytes: 40,
		}}
		if client {
			engine.s.LocalTCP = "192.168.20.5:22000"
		}
		ctx := t.Context()
		m.MaintainRoutes(ctx, engine)
		assert := func(want bool) {
			t.Helper()
			local, peer, ok := m.sessionLAN(ctx, engine, "peer")
			if ok != want || ok && (local != engine.s.PhysicalLocal || peer != engine.s.PhysicalPeer) {
				t.Fatal("unexpected LAN decision", ok)
			}
		}
		assert(false)
		engine.s.Bytes++
		assert(true)
		m.strategy["peer"].last = time.Now().Add(-6 * time.Second)
		m.MaintainRoutes(ctx, engine)
		assert(true)
		if client && len(engine.addresses) != 1 || !client && len(engine.addresses) != len(native) {
			t.Fatal("inbound port learned or outbound TCP not pinned")
		}
		engine.paused = true
		assert(false)
		engine.paused = false
		engine.s.Started = engine.s.Started.Add(time.Second)
		assert(false)
		engine.s.Started = engine.s.Started.Add(-time.Second)
		engine.s.Channel = "tailnet"
		assert(false)
	}
}
