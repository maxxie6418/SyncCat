package tailnet

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
)

type routeEngineFixture struct {
	addresses []string
	paused    bool
	failWrite bool
}

func (e *routeEngineFixture) PeerRouting(context.Context, string) ([]string, bool, error) {
	return e.addresses, e.paused, nil
}

func (e *routeEngineFixture) WritePeerRouting(_ context.Context, _ string, addresses []string, paused *bool) error {
	if addresses != nil && e.failWrite {
		return errors.New("interrupted engine update")
	}
	if addresses != nil {
		e.addresses = slices.Clone(addresses)
	}
	if paused != nil {
		e.paused = *paused
	}
	return nil
}

func (*routeEngineFixture) BridgeTargets(context.Context) (string, []string, error) {
	return "127.0.0.1:22099", []string{"peer"}, nil
}

func setupSelectedRoute(t *testing.T) (*Manager, []string) {
	t.Helper()
	m := New(t.TempDir())
	if err := os.MkdirAll(m.root, 0700); err != nil {
		t.Fatal(err)
	}
	native := []string{"tcp://192.0.2.1:22000", "dynamic"}
	entry := &binding{Scope: nodeScope{Self: "local", Tailnet: "test"}, Node: "remote", Route: &route{
		Native: native, Endpoint: "127.0.0.1:20333",
	}}
	if err := m.saveBinding("peer", entry); err != nil {
		t.Fatal(err)
	}
	return m, native
}

func TestInterruptedNativeRestoreResumesOnlyTemporaryPause(t *testing.T) {
	m, native := setupSelectedRoute(t)
	engine := &routeEngineFixture{addresses: bridgeAddress("127.0.0.1:20333"), failWrite: true}
	if err := m.SetRoute(context.Background(), engine, "peer", "native"); err == nil || !engine.paused {
		t.Fatalf("expected an interruption after temporary pause: %v", err)
	}
	engine.failWrite = false
	root := m.root
	m = &Manager{root: root, outbound: make(map[string]*relayListener), bridgePolicy: newBridgePolicy()}
	m.loadBindings()
	m.MaintainRoutes(context.Background(), engine)
	if engine.paused || !slices.Equal(engine.addresses, native) || m.bindings["peer"].Route != nil {
		t.Fatalf("recovery did not settle the saved native route: %+v", engine)
	}
}

func TestNativeRestoreKeepsUserPauseAndExternalAddresses(t *testing.T) {
	m, _ := setupSelectedRoute(t)
	custom := []string{"tcp://192.0.2.100:22000"}
	engine := &routeEngineFixture{addresses: custom, paused: true}
	if err := m.SetRoute(context.Background(), engine, "peer", "native"); err != nil {
		t.Fatal(err)
	}
	if !engine.paused || !slices.Equal(engine.addresses, custom) || m.bindings["peer"].Route != nil {
		t.Fatalf("restore changed an external address or user pause: %+v", engine)
	}
}
