//go:build synccat_integration

package syncthing

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInviteBridgeTCP(t *testing.T) { testInviteBridge(t, "") }

func TestInviteBridgeNetworkChange(t *testing.T) {
	OptInSync(t)
	parent := NewLoopbackPeer(t, false)
	parent.nativeSync = true
	ctx := t.Context()
	start := func() *InviteBridge {
		t.Helper()
		b, err := parent.NewInviteBridge(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		return b
	}
	sender, receiver := start(), start()
	current, err := parent.discoveryRelay(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	change := NetworkRequest{Service: "relay", Mode: "off", Revision: current.Relay.Revision}
	if _, err = parent.discoveryRelay(ctx, &change); err != nil || sender.Renew() != nil {
		t.Fatal("no-op changed invitation network", err)
	}
	// Restore a prior configuration that allows relays but contains no
	// relay listeners. Both generations are strictly loopback-only.
	parent.networkUndo = map[string]networkHistory{"relay": {
		Before: networkOptions{ListenAddresses: []string{parent.Address}, RelaysEnabled: true},
		After:  current.Relay.Revision,
	}}
	change.Mode = "undo"
	if _, err = parent.discoveryRelay(ctx, &change); err != nil {
		t.Fatal(err)
	}
	for _, b := range []*InviteBridge{sender, receiver} {
		if b.Renew() == nil {
			t.Fatal("old invitation network still reusable after changing relay settings")
		}
		select {
		case <-b.Done():
		case <-time.After(6 * time.Second):
			t.Fatal("old invitation engine still running")
		}
	}
	fresh := start()
	var after networkOptions
	if err := fresh.engine.rest(ctx, "GET", "config/options", nil, &after); err != nil || !after.RelaysEnabled || fresh.Renew() != nil {
		t.Fatal("new engine failed to inherit settings", err)
	}
}

func TestInviteBridgeRelay(t *testing.T) {
	relay := os.Getenv("SYNCCAT_TEST_INVITE_RELAY")
	if relay == "" {
		t.Skip("requires an explicitly configured isolated loopback relay")
	}
	testInviteBridge(t, relay)
}

func testInviteBridge(t *testing.T, relay string) {
	OptInSync(t)
	main := NewLoopbackPeer(t, false)
	ctx := t.Context()
	open := func() *InviteBridge {
		boot, cancel := context.WithCancel(ctx)
		defer cancel()
		b, err := main.NewIsolatedInviteBridge(boot, relay)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		if err = b.Renew(); err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, b := open(), open()
	if a.ID() == b.ID() || a.ID() == main.ID || b.ID() == main.ID {
		t.Fatal("reused an identity")
	}
	if err := b.ConnectAt(ctx, a.ID(), []string{"dynamic"}); err == nil {
		t.Fatal("accepted non-test address")
	}
	var err error
	if relay == "" {
		err = b.ConnectAt(ctx, a.ID(), []string{a.Address()})
	} else {
		err = b.Connect(ctx, a.ID())
	}
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	send := func(src, dst *InviteBridge) InviteOffer {
		raw := make([]byte, 6144)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		offer := InviteOffer{src.ID(), id, base64.RawURLEncoding.EncodeToString(raw)}
		if err := src.Offer(ctx, dst.ID(), id, offer.Label); err != nil {
			t.Fatal(err)
		}
		if err := src.Offer(ctx, dst.ID(), id, offer.Label); err != nil {
			t.Fatal(err)
		}
		if err := src.Offer(ctx, dst.ID(), id, offer.Label[1:]); err == nil {
			t.Fatal("allowed silent replacement")
		}
		return offer
	}
	request := send(b, a)
	if _, connected, err := b.PollWithConnections(ctx, false); err != nil || len(connected) != 0 {
		t.Fatal("configured but unaccepted peer reported as connected", err)
	}
	if err := b.Offer(ctx, a.ID(), strings.Repeat("a", 32), request.Label+"X"); err == nil {
		t.Fatal("oversized offer")
	}
	wait := func(dst *InviteBridge, want InviteOffer) {
		AwaitLoopback(t, "complete offer", 45*time.Second, 150*time.Millisecond, func() bool {
			all, err := dst.Poll(ctx, dst == a)
			if err != nil {
				t.Fatal(err)
			}
			if len(all) == 0 {
				return false
			}
			if len(all) != 1 || all[0] != want {
				t.Fatal("disclosed partial or mismatched envelope")
			}
			return true
		})
	}
	wait(a, request)
	AwaitLoopback(t, "active destination for published request", 10*time.Second, 100*time.Millisecond, func() bool {
		_, connected, err := b.PollWithConnections(ctx, false)
		return err == nil && connected[id] == a.ID()
	})
	reply := send(a, b)
	wait(b, reply)
	for _, bridge := range []*InviteBridge{a, b} {
		var opts struct {
			networkOptions
			NATEnabled, CrashReportingEnabled, StartBrowser bool
			URaccepted, AutoUpgradeIntervalH                int
		}
		if err := bridge.engine.rest(ctx, "GET", "config/options", nil, &opts); err != nil || opts.GlobalAnnounceEnabled || opts.LocalAnnounceEnabled || opts.RelaysEnabled != (relay != "") || opts.NATEnabled || opts.CrashReportingEnabled || opts.StartBrowser || opts.URaccepted != -1 || opts.AutoUpgradeIntervalH != 0 || !slices.Equal(opts.ListenAddresses, []string{bridge.Address()}) {
			t.Fatal("network isolation failure")
		}
		var devices []struct {
			DeviceID                      string
			AutoAcceptFolders, Introducer bool
			Addresses                     []string
		}
		if err := bridge.engine.rest(ctx, "GET", "config/devices", nil, &devices); err != nil || len(devices) != 2 {
			t.Fatal("unexpected peers")
		}
		for _, device := range devices {
			if device.DeviceID == bridge.ID() {
				continue
			}
			if device.Introducer || device.AutoAcceptFolders {
				t.Fatal("trusted unknown candidate")
			}
			if relay != "" && !slices.Equal(device.Addresses, []string{relay}) {
				t.Fatal("non-relay address")
			}
			conn, err := bridge.engine.connections(ctx)
			want := "tcp"
			if relay != "" {
				want = "relay"
			}
			if err != nil || connectionPath(conn.Connections[device.DeviceID].mainConnection().Type) != want {
				t.Fatal("wrong transport")
			}
		}
		var folders []struct {
			Paused bool
			Type   string
			Path   string
		}
		if err := bridge.engine.rest(ctx, "GET", "config/folders", nil, &folders); err != nil || len(folders) != 8 {
			t.Fatal("unexpected folder count")
		}
		for _, folder := range folders {
			if !folder.Paused || folder.Type != "sendonly" || !strings.HasPrefix(folder.Path, filepath.Join(bridge.engine.root, "empty")+string(filepath.Separator)) {
				t.Fatal("non-isolated folder")
			}
			if _, err := os.Stat(folder.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("created folder")
			}
		}
	}
	if err := b.Withdraw(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, connected, err := b.PollWithConnections(ctx, false); err != nil || len(connected) != 0 {
		t.Fatal("withdrawn request retained progress", err)
	}
	AwaitLoopback(t, "withdrawn offer", 10*time.Second, 100*time.Millisecond, func() bool {
		got, err := a.engine.invitations(ctx)
		return err == nil && len(got) == 0
	})
	wait(b, reply)
	if err := a.Forget(ctx, b.ID()); err != nil {
		t.Fatal(err)
	}
	var remaining []any
	if err := a.engine.rest(ctx, "GET", "config/folders", nil, &remaining); err != nil || len(remaining) != 0 {
		t.Fatal("orphaned response")
	}
	root := a.engine.root
	a.Close()
	a.Close()
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left bridge files")
	}
	b.mu.Lock()
	b.expires = time.Now()
	b.timer.Reset(time.Millisecond)
	b.mu.Unlock()
	select {
	case <-b.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("did not expire")
	}
	if err := b.Renew(); !errors.Is(err, errBridgeClosed) {
		t.Fatal("revived expired engine")
	}
	if main.Snapshot(ctx).Device != main.ID {
		t.Fatal("main engine affected")
	}
	var devs, folders []any
	main.Rest(t, "GET", "config/devices", nil, &devs)
	main.Rest(t, "GET", "config/folders", nil, &folders)
	if len(devs) != 1 || len(folders) != 0 {
		t.Fatal("main engine configuration touched")
	}
}

func TestInviteBridgeInheritsOnlyAuthorizedNetwork(t *testing.T) {
	OptInSync(t)
	parent := NewLoopbackPeer(t, false)
	// Exercise both normal transports but never bind a non-loopback IP.
	listeners := []string{parent.Address, "quic://127.0.0.1:0"}
	parent.Rest(t, "PATCH", "config/options", map[string]any{"listenAddresses": listeners}, nil)
	parent.nativeSync = true
	ctx := t.Context()
	bridge, err := parent.NewInviteBridge(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bridge.Close)
	if bridge.id == parent.ID || bridge.engine.home == parent.home || bridge.engine.address == parent.address {
		t.Fatal("shared engine state")
	}
	var after, child networkOptions
	parent.Rest(t, "GET", "config/options", nil, &after)
	if !slices.Equal(after.ListenAddresses, listeners) {
		t.Fatal("altered original network")
	}
	if err := bridge.engine.rest(ctx, "GET", "config/options", nil, &child); err != nil || child.LocalAnnounceEnabled || child.GlobalAnnounceEnabled || child.RelaysEnabled || !slices.Equal(child.ListenAddresses, []string{"tcp://127.0.0.1:0", "quic://127.0.0.1:0"}) {
		t.Fatal("child broadened network")
	}
	AwaitLoopback(t, "ephemeral TCP and QUIC listeners", 10*time.Second, 100*time.Millisecond, func() bool {
		var status struct{ ConnectionServiceStatus map[string]dataListener }
		if err := bridge.engine.rest(ctx, "GET", "system/status", nil, &status); err != nil {
			t.Fatal(err)
		}
		ready := make(map[string]bool)
		for _, entry := range status.ConnectionServiceStatus {
			if entry.Error != nil {
				return false
			}
			for _, addr := range entry.LANAddresses {
				u, err := url.Parse(addr)
				if err == nil && u.Hostname() == "127.0.0.1" && u.Port() != "" && u.Port() != "0" && addr != parent.Address {
					ready[u.Scheme] = true
				}
			}
		}
		return ready["tcp"] && ready["quic"]
	})
	if err := bridge.ConnectAt(ctx, parent.ID, []string{parent.Address}); err == nil {
		t.Fatal("production accepted injected target")
	}
	if err := bridge.Connect(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	bridge.mu.Lock()
	bridge.peers[parent.ID] = time.Now().Add(-time.Second)
	bridge.mu.Unlock()
	if _, err := bridge.Poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	devices, err := bridge.engine.devices(ctx)
	if err != nil || len(devices) != 1 || devices[0].ID != bridge.ID() {
		t.Fatal("stale candidate retained")
	}
	bridge.mu.Lock()
	root := bridge.engine.root
	err = bridge.engine.cmd.Process.Kill()
	bridge.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-bridge.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("engine exit not detected")
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("state retained after child exit")
	}
}
