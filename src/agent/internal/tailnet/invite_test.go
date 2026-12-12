package tailnet

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"

	"tailscale.com/ipn/ipnstate"
)

type interruptedInviteEngine struct {
	routeEngineFixture
	attempts int
}

func (e *interruptedInviteEngine) BridgeTargets(context.Context) (string, []string, error) {
	e.attempts++
	return "", nil, errors.New("interrupted before writing the route journal")
}

func TestInviteRetryOnlyContinuesItsOwnBinding(t *testing.T) {
	for _, step := range []string{"retry", "identity first", "manual rebind", "native", "interrupted unbind", "unreadable blocks"} {
		t.Run(step, func(t *testing.T) {
			f := newIdentityFixture(t)
			ctx, addr := t.Context(), f.peer.TailscaleIPs[0]
			engine := &interruptedInviteEngine{}
			engine.addresses = []string{"dynamic"}
			if step == "identity first" {
				if added, err := f.BindIdentity(ctx, f.view(t), "device", addr); !added || err != nil {
					t.Fatalf("identity binding failed: %v", err)
				}
			} else if err := f.BindInvite(ctx, engine, "device", addr, true); err == nil || engine.attempts != 1 || f.bindings["device"].Node != "remote" {
				t.Fatalf("missing initial interrupted invitation: %v", err)
			}
			var err error
			switch step {
			case "manual rebind":
				err = f.Bind(ctx, "device", "remote")
			case "native":
				err = f.SetRoute(ctx, engine, "device", "native")
			case "interrupted unbind":
				err = f.setIdentityBlocked("device", true) // Binding removal has not committed yet.
			}
			if err != nil {
				t.Fatal(err)
			}
			reloaded := New(filepath.Dir(f.root))
			reloaded.client, reloaded.server = f.client, f.server
			if step == "unreadable blocks" {
				reloaded.blockError = errors.New("cannot read opt-outs")
			}
			before := engine.attempts
			err = reloaded.BindInvite(ctx, engine, "device", addr, true)
			if step == "retry" {
				if err == nil || engine.attempts != before+1 {
					t.Fatalf("uninterrupted invitation lost its retry: %v", err)
				}
				return
			}
			if engine.attempts != before || (err != nil) != (step == "unreadable blocks") {
				t.Fatalf("invitation ignored an existing policy: attempts %d -> %d, error %v", before, engine.attempts, err)
			}
		})
	}
}

func TestInviteBindingPreservesUserChoice(t *testing.T) {
	m, _ := setupSelectedRoute(t)
	ctx := t.Context()
	if err := m.BindInvite(ctx, nil, "peer", netip.Addr{}, false); err != nil {
		t.Fatal("an existing device should not need automatic binding")
	}
	if err := m.BindInvite(ctx, nil, "peer", netip.Addr{}, true); err == nil {
		t.Fatal("disconnected Tailnet reported binding success")
	}
	entry := m.bindings["peer"]
	if apply, err := m.prepareInviteBinding("peer", entry.Scope, &ipnstate.PeerStatus{ID: "different"}); err == nil || apply {
		t.Fatal("an existing binding could be replaced")
	}
	for _, test := range []struct {
		invited bool
		route   *route
		apply   bool
	}{
		{false, nil, false},
		{false, &route{Pending: true}, false},
		{true, nil, true},
		{true, entry.Route, false},
		{true, &route{Pending: true}, true},
		{true, &route{Pending: true, Restore: true}, false},
	} {
		entry.Auto, entry.InvitePending = true, test.invited
		entry.Route = test.route
		m.bindings["peer"] = entry
		if apply, err := m.prepareInviteBinding("peer", entry.Scope, &ipnstate.PeerStatus{ID: "remote"}); err != nil || apply != test.apply {
			t.Fatalf("wrong route retry decision: %v, %v", apply, err)
		}
	}
}

func TestInviteRetryCompletesInterruptedRoute(t *testing.T) {
	for _, step := range []string{"temporary pause", "bridge written", "user pause", "user address"} {
		t.Run(step, func(t *testing.T) {
			m, _ := setupSelectedRoute(t)
			endpoint := attachTestRelay(t, m, "peer", "127.0.0.1:1")
			entry := m.bindings["peer"]
			entry.Auto, entry.InvitePending = true, true
			entry.Route = &route{Native: []string{"dynamic"}, Endpoint: endpoint, Pending: true, Resume: true}
			engine := &routeEngineFixture{addresses: []string{"dynamic"}}
			switch step {
			case "temporary pause":
				engine.paused = true
			case "bridge written":
				engine.addresses = bridgeAddress(endpoint)
			case "user pause":
				entry.Route.Resume, engine.paused = false, true
			case "user address":
				engine.addresses = []string{"tcp://192.0.2.1:22000"}
			}
			if err := m.saveBinding("peer", &entry); err != nil {
				t.Fatal(err)
			}
			original := *engine
			err := m.BindInvite(t.Context(), engine, "peer", netip.MustParseAddr("100.64.0.2"), true)
			if step == "user pause" || step == "user address" {
				if err == nil || engine.paused != original.paused || !slices.Equal(engine.addresses, original.addresses) {
					t.Fatal("user policy was overwritten or the interrupted route was reported as complete")
				}
				return
			}
			r := m.bindings["peer"].Route
			if err != nil || r.Pending || r.Resume || m.bindings["peer"].InvitePending || engine.paused || !slices.Equal(engine.addresses, bridgeAddress(endpoint)) {
				t.Fatalf("interrupted route did not settle: %v", err)
			}
		})
	}
}
