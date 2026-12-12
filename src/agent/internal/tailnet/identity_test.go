package tailnet

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
)

// Supply only the local status API. The tsnet server is a generation token
// and must never be started or dialed by these tests.
type identityFixture struct {
	*Manager
	status ipnstate.Status
	peer   *ipnstate.PeerStatus
	body   atomic.Value
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	f := &identityFixture{Manager: New(t.TempDir())}
	if err := os.MkdirAll(f.root, 0700); err != nil {
		t.Fatal(err)
	}
	f.peer = &ipnstate.PeerStatus{
		ID: "remote", HostName: "synccat-owner", DNSName: "office.example.ts.net.",
		Online: true, InNetworkMap: true,
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2"), netip.MustParseAddr("fd7a:115c:a1e0::2")},
	}
	f.status = ipnstate.Status{
		BackendState: "Running", TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")},
		Self: &ipnstate.PeerStatus{ID: "local"}, CurrentTailnet: &ipnstate.TailnetStatus{StableID: "network"},
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{{}: f.peer},
	}
	f.publish(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/status" {
			t.Errorf("unexpected local API %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(f.body.Load().([]byte))
	}))
	t.Cleanup(api.Close)
	f.client = &local.Client{OmitAuth: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", api.Listener.Addr().String())
	}}
	f.server = &tsnet.Server{}
	return f
}

func (f *identityFixture) publish(t *testing.T) {
	t.Helper()
	body, err := json.Marshal(f.status)
	if err != nil {
		t.Fatal(err)
	}
	f.body.Store(body)
}

func (f *identityFixture) view(t *testing.T) *IdentityNetwork {
	t.Helper()
	f.publish(t)
	view, err := f.IdentityNetwork(t.Context())
	if err != nil || view == nil {
		t.Fatalf("no identity snapshot: %v", err)
	}
	return view
}

func TestIdentityInviteGuardPinsBothDirections(t *testing.T) {
	for _, direction := range []string{"listener", "dialer"} {
		for _, change := range []string{"tailnet", "self", "node at same IP", "tsnet restarted"} {
			t.Run(direction+"/"+change, func(t *testing.T) {
				f := newIdentityFixture(t)
				ctx, addr := t.Context(), f.peer.TailscaleIPs[0]
				guarded := f.CaptureInvite(ctx, direction == "listener")(ctx, addr)
				valid := func() bool {
					scope, ok := scopeOf(&f.status)
					return ok && validInviteTarget(guarded, f.Manager, scope, string(f.peer.ID), addr)
				}
				if !f.VerifyInvite(guarded, addr) || !valid() || f.VerifyInvite(guarded, f.peer.TailscaleIPs[1]) {
					t.Fatal("invitation not pinned to original peer address")
				}
				switch change {
				case "tailnet":
					f.status.CurrentTailnet.StableID = "other-network"
				case "self":
					f.status.Self.ID = "other-self"
				case "node at same IP":
					f.peer.ID = "other-remote"
				case "tsnet restarted":
					f.server = &tsnet.Server{}
				}
				f.publish(t)
				if f.VerifyInvite(guarded, addr) || valid() {
					t.Fatal("stale connection accepted for a different identity")
				}
				engine := &interruptedInviteEngine{}
				engine.addresses = []string{"dynamic"}
				if err := f.BindInvite(guarded, engine, "device", addr, true); err != errIdentity || engine.attempts != 0 || len(f.bindings) != 0 {
					t.Fatalf("stale invitation reached binding or routing: %v", err)
				}
			})
		}
	}
}

func TestIdentityFiltersAddressesAndRechecksOwnership(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	extra := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.1"),
		netip.MustParseAddr("100.100.100.100"), f.status.TailscaleIPs[0]}
	f.peer.TailscaleIPs = append(f.peer.TailscaleIPs, extra...)
	ip := f.peer.TailscaleIPs[0]
	other := &ipnstate.PeerStatus{ID: "nas", HostName: "nas", InNetworkMap: true, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.3")}}
	f.status.Peer[key.NewNode().Public()] = other
	view := f.view(t)
	if view.Self != "local" || view.Tailnet != "network" || len(view.Peers) != 2 || view.Peers[0].IsSyncCat ||
		!view.Peers[1].Online || !view.Peers[1].IsSyncCat || !slices.Equal(view.Peers[1].Addresses, f.peer.TailscaleIPs[:2]) {
		t.Fatalf("unexpected candidate list: %+v", view.Peers)
	}
	for _, addr := range extra {
		if view.NodeForIP(addr) != "" {
			t.Fatal("accepted non-peer address")
		}
		if _, err := view.Dial(ctx, addr); err == nil {
			t.Fatal("attempted to dial outside visible nodes")
		}
	}
	if view.NodeForIP(ip) != "remote" || view.NodeForIP(f.peer.TailscaleIPs[1]) != "remote" {
		t.Fatal("lost direct IPv4 or IPv6 address")
	}
	other.TailscaleIPs = []netip.Addr{ip}
	f.publish(t)
	if _, err := f.IdentityNetwork(ctx); err == nil {
		t.Fatal("accepted ambiguous address")
	}
	f.peer.TailscaleIPs = []netip.Addr{netip.MustParseAddr("100.64.0.4")}
	f.publish(t)
	if _, err := f.BindIdentity(ctx, view, "device", ip); err == nil || len(f.bindings) != 0 {
		t.Fatal("a reassigned IP authorized a different node")
	}
	f.peer.Expired, other.ShareeNode = true, true
	if current := f.view(t); len(current.Peers) != 0 {
		t.Fatal("expired or shared nodes offered for automatic binding")
	}
}

func TestIdentityRespectsExistingBindingRouteAndScope(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	view := f.view(t)
	ip := f.peer.TailscaleIPs[0]
	legacy := binding{Scope: nodeScope{Self: "local", Tailnet: "network"}, Node: "remote",
		Route: &route{Native: []string{"dynamic"}, Endpoint: "127.0.0.1:23456"}}
	if err := f.saveBinding("device", &legacy); err != nil {
		t.Fatal(err)
	}
	if id, ok := f.IdentityTarget(view, "device"); !ok || id != "remote" {
		t.Fatal("same-scope existing node unavailable")
	}
	if added, err := f.BindIdentity(ctx, view, "device", ip); err != nil || added || f.bindings["device"] != legacy {
		t.Fatalf("repeated proof modified user binding: %v", err)
	}
	if _, err := f.BindIdentity(ctx, view, "different-device", ip); err == nil {
		t.Fatal("two devices claimed one Tailnet node")
	}
	if err := f.Unbind("device"); err == nil || f.SelectedRoute("device") != "tailnet" {
		t.Fatal("active route dropped without restoration")
	}
	f.status.CurrentTailnet.StableID = "new-network"
	current := f.view(t)
	if view.SameNode(current) {
		t.Fatal("reused listener across networks")
	}
	if _, allowed := f.IdentityTarget(current, "device"); allowed {
		t.Fatal("cross-scope identity offered")
	}
	if _, err := f.BindIdentity(ctx, view, "device", ip); err == nil {
		t.Fatal("old proof accepted after changing networks")
	}
	f.status.CurrentTailnet.StableID = "network"
	f.status.Self.ID = "other"
	f.publish(t)
	if _, err := f.BindIdentity(ctx, view, "device", ip); err == nil {
		t.Fatal("old proof accepted for another local identity")
	}
	f.status.Self.ID = "local"
	f.server = &tsnet.Server{}
	if view.SameNode(f.view(t)) {
		t.Fatal("reused listener after restarting tsnet")
	}
	if _, err := f.BindIdentity(ctx, view, "device", ip); err == nil {
		t.Fatal("old proof accepted for another listener")
	}
}

func TestIdentityManualUnbindPersistsAndManualBindOverrides(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	ip := f.peer.TailscaleIPs[0]
	view := f.view(t)
	if node, ok := f.IdentityTarget(view, "device"); !ok || node != "" {
		t.Fatal("unbound device unavailable")
	}
	if added, err := f.BindIdentity(ctx, view, "device", ip); err != nil || !added || f.SelectedRoute("device") != "native" {
		t.Fatalf("automatic binding changed route or failed: %v", err)
	}
	reload := func() {
		next := New(filepath.Dir(f.root))
		next.client, next.server = f.client, f.server
		f.Manager = next
	}
	check := func(bound, auto, blocked bool) {
		t.Helper()
		p := f.DevicePresence(ctx, map[string]bool{"device": false})["device"]
		d, err := f.DeviceNetwork(ctx, "device")
		if err != nil || p.Bound != bound || p.AutoBound != auto || p.AutoBlocked != blocked ||
			d.Bound != bound || d.TailnetAutoBound != auto || d.TailnetAutoBlocked != blocked {
			t.Fatalf("inconsistent binding status: %+v %+v %v", p, d, err)
		}
	}
	reload()
	check(true, true, false)
	if err := f.Unbind("device"); err != nil {
		t.Fatal(err)
	}
	reload()
	check(false, false, true)
	if _, ok := f.IdentityTarget(view, "device"); ok {
		t.Fatal("opted-out target offered for binding")
	}
	if _, err := f.BindIdentity(ctx, view, "device", ip); err == nil {
		t.Fatal("in-flight proof restored a removed binding")
	}
	if err := f.BindInvite(ctx, nil, "device", ip, true); err != nil || len(f.bindings) != 0 {
		t.Fatal("invitation retry restored a removed binding")
	}
	if err := f.Bind(ctx, "device", "remote"); err != nil {
		t.Fatal(err)
	}
	reload()
	check(true, false, false)
	if err := f.Unbind("device"); err != nil {
		t.Fatal(err)
	}
	if err := f.Forget("device"); err != nil {
		t.Fatal(err)
	}
	reload()
	check(false, false, false)
}

func TestIdentityFailuresRemainClosed(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	ip := f.peer.TailscaleIPs[0]
	view := f.view(t)
	if _, err := f.BindIdentity(ctx, view, "device", ip); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.root, "identity-blocked.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := f.Unbind("device"); err == nil || f.bindings["device"].Node != "remote" {
		t.Fatal("unsaved opt-out removed current binding")
	}
	next := New(filepath.Dir(f.root))
	next.client, next.server = f.client, f.server
	if _, ok := next.IdentityTarget(view, "other"); ok || next.blockError == nil {
		t.Fatal("unreadable opt-out table allowed auto-binding")
	}
	past := time.Now().Add(-time.Minute)
	f.status.Self.KeyExpiry = &past
	f.publish(t)
	if current, err := f.IdentityNetwork(ctx); err != nil || current != nil {
		t.Fatal("expired local identity was still active")
	}
}

func TestInterruptedUnbindKeepsBridgeClosed(t *testing.T) {
	ctx := t.Context()
	m, _ := setupSelectedRoute(t)
	entry := m.bindings["peer"]
	entry.Route = nil
	if err := m.saveBinding("peer", &entry); err != nil {
		t.Fatal(err)
	}
	if err := m.setIdentityBlocked("peer", true); err != nil {
		t.Fatal(err)
	}
	// Simulate a restart between persisting the opt-out and removing the
	// original binding. Both sockets are supplied locally.
	m = New(filepath.Dir(m.root))
	attachTestRelay(t, m, "peer", "127.0.0.1:1")
	if err := m.RefreshBridge(ctx, "127.0.0.1:22099", []string{"peer"}); err != nil {
		t.Fatal(err)
	}
	if id, _ := m.bridgePolicy.inbound(entry.Scope, "remote"); id != "" {
		t.Error("interrupted unbind re-authorized an incoming bridge")
	}
	if _, err := m.openOutgoing(ctx, "peer", ""); err == nil {
		t.Error("interrupted unbind allowed an outgoing bridge")
	}
	d, err := m.DeviceNetwork(ctx, "peer")
	p := m.DevicePresence(ctx, map[string]bool{"peer": false})["peer"]
	if err != nil || d.Bound || !d.TailnetAutoBlocked || p.Bound || !p.AutoBlocked {
		t.Errorf("interrupted unbind reported an active binding: %+v %+v %v", d, p, err)
	}
}
