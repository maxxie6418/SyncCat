package tailnet

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"synccat/agent/internal/network"
)

func strategyFixture(t *testing.T, mode string, native bool) (*Manager, *routeEngineFixture, []string) {
	t.Helper()
	m, original := setupSelectedRoute(t)
	engine := &routeEngineFixture{addresses: bridgeAddress("127.0.0.1:20333")}
	if native {
		if err := m.SetRoute(t.Context(), engine, "peer", "native"); err != nil {
			t.Fatal(err)
		}
	}
	entry := m.bindings["peer"]
	entry.Preference = &routePreference{Mode: mode}
	if err := m.saveBinding("peer", &entry); err != nil {
		t.Fatal(err)
	}
	m.strategy = map[string]*routeMemory{"peer": {}}
	return m, engine, original
}

func TestStrategyWaitsForWorkAndFailureWindow(t *testing.T) {
	ctx := t.Context()
	m, engine, original := strategyFixture(t, "auto-tailnet", false)
	var transitions []string
	m.ObserveRouteChanges(func(_ time.Time, device, target string, complete, failed bool) {
		if device != "peer" || failed || complete != (len(transitions)%2 == 1) {
			t.Fatal("unexpected automatic route event")
		}
		transitions = append(transitions, target)
	})
	start := time.Now()
	failed := network.RouteSample{Shared: true, Pending: true}
	stable := network.RouteSample{Shared: true, Connected: true, Channel: "tailnet"}
	observe := func(sec int, sample network.RouteSample) {
		m.considerRoute(ctx, engine, "peer", sample, true, start.Add(time.Duration(sec)*time.Second))
	}
	for _, sample := range []network.RouteSample{{Shared: true}, {Pending: true}, {Pending: true, Shared: true, Paused: true}} {
		for i := 0; i <= 40; i += 10 {
			observe(i, sample)
		}
		start = start.Add(50 * time.Second)
	}
	for i := 0; i <= 20; i += 10 {
		observe(i, failed)
	}
	observe(25, stable)
	for i := 30; i <= 50; i += 10 {
		observe(i, failed)
	}
	if m.SelectedRoute("peer") != "tailnet" || engine.paused {
		t.Fatal("idle, unshared, paused or brief failure changed route")
	}
	observe(60, failed)
	if !slices.Equal(engine.addresses, original) || engine.paused || m.bindings["peer"].Preference.TrialFrom != "tailnet" {
		t.Fatalf("fallback lost native list or trial: %+v", engine)
	}
	confirmed := network.RouteSample{Shared: true, Connected: true, Channel: "tcp"}
	observe(70, confirmed)
	if m.bindings["peer"].Preference.TrialFrom != "" {
		t.Fatal("connected fallback not confirmed")
	}
	attachTestRelay(t, m, "peer", "127.0.0.1:22222")
	for i := 80; i <= 230; i += 10 {
		observe(i, confirmed)
	}
	if m.SelectedRoute("peer") != "native" {
		t.Fatal("cooldown or preferred stability not observed")
	}
	observe(240, confirmed)
	if !slices.Equal(transitions, []string{"native", "native", "tailnet", "tailnet"}) {
		t.Fatal("missing route records")
	}
	if m.SelectedRoute("peer") != "tailnet" {
		t.Fatal("did not return after cooldown and stable window")
	}
	// Reload without carrying any transient counters. The journal must still
	// restore the working native path after an unconfirmed trial.
	reloaded := &Manager{root: m.root, outbound: map[string]*relayListener{}, bridgePolicy: newBridgePolicy(), strategy: map[string]*routeMemory{"peer": {}}}
	reloaded.loadBindings()
	m = reloaded
	observe(275, failed)
	if m.SelectedRoute("peer") != "native" || !slices.Equal(engine.addresses, original) || engine.paused {
		t.Fatal("unconfirmed switch did not roll back")
	}
	for i := 280; i <= 560; i += 10 {
		observe(i, confirmed)
	}
	if m.SelectedRoute("peer") != "native" || m.strategy["peer"].state != "等待首选通道状态变化" {
		t.Fatal("retried a failed preferred path on unchanged evidence")
	}
}

func TestStrategyManualPauseAndRevocation(t *testing.T) {
	m, engine, original := strategyFixture(t, "auto-tailnet", false)
	if m.CanEditNativeAddress("peer") {
		t.Fatal("address editing during strategy")
	}
	engine.paused = true
	if err := m.ConfigureRoute(t.Context(), engine, "peer", "auto-native"); err == nil {
		t.Fatal("accepted a new preference for paused device")
	}
	if err := m.ConfigureRoute(t.Context(), engine, "peer", "native"); err != nil {
		t.Fatal(err)
	}
	if m.bindings["peer"].Preference != nil || !m.CanEditNativeAddress("peer") || !engine.paused || !slices.Equal(engine.addresses, original) {
		t.Fatal("manual override changed pause or lost original address")
	}
	engine.paused = false
	attachTestRelay(t, m, "peer", "127.0.0.1:22222")
	if err := m.ConfigureRoute(t.Context(), engine, "peer", "auto-native"); err != nil {
		t.Fatal(err)
	}
	if !m.CanRetryNative("peer") || m.CanEditNativeAddress("peer") {
		t.Fatal("retry permission or edit guard")
	}
	if err := m.ConfigureRoute(t.Context(), engine, "peer", "lan-tailnet"); err == nil {
		t.Fatal("permitted LAN without verification")
	}
	if runtime.GOOS != "windows" {
		if err := m.ConfigureRoute(t.Context(), engine, "peer", "lan-native"); err == nil {
			t.Fatal("permitted container LAN")
		}
	}
	if err := m.ConfigureRoute(t.Context(), engine, "peer", "native"); err != nil {
		t.Fatal(err)
	}
	if err := m.Unbind("peer"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.bindings["peer"]; ok || m.strategy["peer"] != nil {
		t.Fatal("unbound preference survived")
	}
}

func TestStrategyLANTrafficAndExternalAddress(t *testing.T) {
	ctx := t.Context()
	m, engine, original := strategyFixture(t, "lan-native", true)
	start := time.Now()
	s := network.RouteSample{Shared: true, Connected: true, Channel: "tcp", LocalTCP: "192.168.18.2:22000", Started: start, Bytes: 100}
	observe := func(sec int) {
		m.considerRoute(ctx, engine, "peer", s, false, start.Add(time.Duration(sec)*time.Second))
	}
	observe(0)
	observe(10)
	s.Started = start.Add(time.Second)
	s.Bytes++
	observe(20)
	if !slices.Equal(engine.addresses, original) || m.strategy["peer"].verified {
		t.Fatal("idle or different session was called LAN")
	}
	s.Bytes++
	observe(30)
	if !slices.Equal(engine.addresses, bridgeAddress(s.LocalTCP)) || !m.strategy["peer"].verified {
		t.Fatal("verified traffic did not set LAN route")
	}
	entry := m.bindings["peer"]
	if !slices.Equal(entry.Preference.Original, original) {
		t.Fatal("fixed address lost")
	}
	s.LocalTCP = ""
	for i := 40; i <= 70; i += 10 {
		observe(i)
	}
	if !slices.Equal(engine.addresses, original) {
		t.Fatal("LAN loss did not restore native addresses")
	}
	engine.addresses = []string{"tcp://192.168.18.5:22000"}
	custom := slices.Clone(engine.addresses)
	if err := m.pinLAN(ctx, engine, "peer", "192.168.18.2:22000", m.bindings["peer"]); err == nil {
		t.Fatal("overrode fixed address")
	}
	if err := m.pinLAN(ctx, engine, "peer", "192.168.18.5:22000", m.bindings["peer"]); err != nil {
		t.Fatal(err)
	}
	engine.addresses = []string{"tcp://192.168.18.6:22000"}
	observe(80)
	if m.bindings["peer"].Preference != nil || slices.Equal(engine.addresses, custom) {
		t.Fatal("external address edit overwritten")
	}
}

func TestStrategyLANFallbackNeverWidensNativeScope(t *testing.T) {
	m, engine, original := strategyFixture(t, "lan-tailnet", true)
	ctx := t.Context()
	start := time.Now()
	const endpoint = "192.168.18.2:22000"
	if err := m.pinLAN(ctx, engine, "peer", endpoint, m.bindings["peer"]); err != nil {
		t.Fatal(err)
	}
	attachTestRelay(t, m, "peer", "127.0.0.1:22222")
	drive := func(from, to int, sample network.RouteSample, available bool) {
		for i := from; i <= to; i += 10 {
			m.considerRoute(ctx, engine, "peer", sample, available, start.Add(time.Duration(i)*time.Second))
		}
	}
	offline := network.RouteSample{Shared: true, Pending: true}
	drive(0, 40, offline, false)
	if !slices.Equal(engine.addresses, bridgeAddress(endpoint)) {
		t.Fatal("unavailable backup changed LAN scope")
	}
	drive(50, 50, offline, true)
	entry := m.bindings["peer"]
	if entry.Route == nil || !slices.Equal(entry.Route.Native, bridgeAddress(endpoint)) || !validPreference(entry) {
		t.Fatalf("Tailnet fallback opened native route: %+v", entry)
	}
	restore := network.RouteSample{Shared: true, Connected: true, Channel: "tailnet", CandidateOnLink: true}
	drive(60, 230, restore, true)
	if !slices.Equal(engine.addresses, bridgeAddress(endpoint)) {
		t.Fatal("return from Tailnet opened full native addresses")
	}
	drive(240, 260, offline, true)
	if m.SelectedRoute("peer") != "tailnet" {
		t.Fatal("failed LAN trial not reverted to Tailnet")
	}
	if err := m.ConfigureRoute(ctx, engine, "peer", "native"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(engine.addresses, original) || m.bindings["peer"].Preference != nil {
		t.Fatal("manual override did not restore fixed and dynamic addresses")
	}
}
