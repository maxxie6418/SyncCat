package tailnet

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
)

// Supply the status and sockets locally. SetRoute, address changes, route
// persistence, session tracking and the TCP relay use the production code.
func attachTestRelay(t *testing.T, m *Manager, device, destination string) string {
	t.Helper()
	current := ipnstate.Status{
		BackendState: "Running", TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")},
		Self: &ipnstate.PeerStatus{ID: "local"}, CurrentTailnet: &ipnstate.TailnetStatus{MagicDNSSuffix: "test"},
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{{}: {ID: "remote", TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}}},
	}
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/localapi/v0/status" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(current)
	}))
	t.Cleanup(status.Close)
	m.client = &local.Client{OmitAuth: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", status.Listener.Addr().String())
	}}
	// Never start tsnet. Its two listeners are already supplied.
	m.server = &tsnet.Server{}
	listen := func() net.Listener {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	m.inbound = &relayListener{Listener: listen(), cancel: func() {}}
	t.Cleanup(m.closeInbound)
	entry := m.bindings[device]
	out := listen()
	m.outbound[device] = m.startRelay(out, func(ctx context.Context, incoming net.Conn) (liveSession, error) {
		peer, err := (&net.Dialer{}).DialContext(ctx, "tcp", destination)
		return liveSession{device: device, engineAddress: incoming.LocalAddr().String(), peer: peer, scope: entry.Scope, node: entry.Node}, err
	})
	t.Cleanup(func() { m.closeOutgoing(device) })
	return out.Addr().String()
}

func TestManualRouteRetryAndReload(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	m := New(state)
	if err := os.MkdirAll(m.root, 0700); err != nil {
		t.Fatal(err)
	}
	entry := binding{Scope: nodeScope{Self: "local", Tailnet: "test"}, Node: "remote"}
	if err := m.saveBinding("peer", &entry); err != nil {
		t.Fatal(err)
	}
	native := []string{"tcp://192.0.2.1:22000", "dynamic"}
	engine := &routeEngineFixture{addresses: native}
	if err := m.SetRoute(ctx, engine, "peer", "tailnet"); err == nil || m.SelectedRoute("peer") != "native" ||
		engine.paused || !slices.Equal(engine.addresses, native) {
		t.Fatal("an unavailable channel changed the native policy")
	}
	target, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	endpoint := attachTestRelay(t, m, "peer", target.Addr().String())
	if err := m.SetRoute(ctx, engine, "peer", "tailnet"); err != nil {
		t.Fatal(err)
	}
	if engine.paused || !slices.Equal(engine.addresses, bridgeAddress(endpoint)) || m.SelectedRoute("peer") != "tailnet" {
		t.Fatal("the retry did not select the bridge")
	}
	if m.HasBridgeSession("peer", endpoint) {
		t.Fatal("the selected route is not evidence of a live session")
	}
	deadline := time.Now().Add(5 * time.Second)
	conn, err := net.DialTimeout("tcp", endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	target.SetDeadline(deadline)
	remote, err := target.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	remote.SetDeadline(deadline)
	if _, err := io.WriteString(conn, "abc"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(remote, buf); err != nil || string(buf) != "abc" || !m.HasBridgeSession("peer", endpoint) {
		t.Fatalf("bridge transfer or path evidence missing: %v", err)
	}
	m.closeOutgoing("peer")
	m = New(state)
	if m.SelectedRoute("peer") != "tailnet" || m.bindings["peer"].Node != entry.Node {
		t.Fatal("saved binding and route were not restored")
	}
	if err := m.SetRoute(ctx, engine, "peer", "native"); err != nil || engine.paused ||
		!slices.Equal(engine.addresses, native) || New(state).SelectedRoute("peer") != "native" {
		t.Fatalf("switching back did not restore the original addresses: %v", err)
	}
}
