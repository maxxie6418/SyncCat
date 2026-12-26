//go:build synccat_integration

package tailnet

import (
	"crypto/sha256"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	st "synccat/agent/internal/syncthing"
)

// Real SyncCat managers and real encrypted engine traffic. Only the
// Tailnet status, identity and underlying sockets are the loopback fixture.
func TestLoopbackRouteTransfer(t *testing.T) {
	st.OptInSync(t)
	a, b := st.NewLoopbackPeer(t, false), st.NewLoopbackPeer(t, false)
	ctx := t.Context()
	// Only A dials. A reverse native connection must not bypass the bridge.
	b.Do(t, st.Request{Action: "add_device", DeviceID: a.ID})
	a.Pair(t, b)
	network := New(a.State)
	a.SetTailnetPathProbe(network.HasBridgeSession)
	native := strings.TrimPrefix(b.Address, "tcp://")
	wait := func(what string, f func() bool) {
		t.Helper()
		st.AwaitLoopback(t, what, 45*time.Second, 100*time.Millisecond, f)
	}
	wait("native pairing", func() bool {
		c := a.Connection(t, b.ID)
		return c.Connected && c.Address == native && b.Connection(t, a.ID).Connected
	})
	id := a.Do(t, st.Request{Action: "add_space", Path: a.Files}).(st.AddSpaceResult).SpaceID
	dst := st.OfferLoopback(t, a, b, id)
	b.Do(t, st.Request{Action: "accept_space", ID: id, Path: dst, DeviceID: a.ID})
	transfer := func(phase, route, endpoint, path string) {
		t.Helper()
		wait("selected and observed route "+phase, func() bool {
			snapshot := a.Snapshot(ctx)
			c := a.Connection(t, b.ID)
			return len(snapshot.Devices) == 1 && snapshot.Devices[0].Path == path && c.Connected && !c.StartedAt.IsZero() && c.OutBytes > 0 && c.Address == endpoint && network.SelectedRoute(b.ID) == route
		})
		file := phase + ".bin"
		payload := make([]byte, 4<<20)
		_, _ = rand.New(rand.NewSource(int64(phase[0]))).Read(payload)
		want := sha256.Sum256(payload)
		c0 := a.Connection(t, b.ID)
		before, err := a.RouteSample(ctx, b.ID, native)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := os.WriteFile(filepath.Join(a.Files, file), payload, 0600); err != nil {
			t.Fatal(err)
		}
		a.Do(t, st.Request{Action: "scan", ID: id})
		wait("received "+file, func() bool {
			got, err := os.ReadFile(filepath.Join(dst, file))
			return err == nil && sha256.Sum256(got) == want
		})
		c := a.Connection(t, b.ID)
		elapsed := time.Since(start)
		sent := c.OutBytes - c0.OutBytes
		if !c.Connected || c.Address != endpoint || c.StartedAt != c0.StartedAt || sent < int64(len(payload)) || network.HasBridgeSession(b.ID, endpoint) != (path == "tailnet") {
			t.Fatalf("selected route did not carry the sample: connected=%v endpointMatch=%v sameLink=%v sent=%d was=%d now=%d bridge=%v", c.Connected, c.Address == endpoint, c.StartedAt == c0.StartedAt, sent, c0.OutBytes, c.OutBytes, network.HasBridgeSession(b.ID, endpoint))
		}
		after, err := a.RouteSample(ctx, b.ID, native)
		if err != nil || after.Channel != path || !after.Connected || after.Paused || !after.Shared ||
			after.LocalTCP != "" || after.CandidateOnLink || after.Started != before.Started || after.Bytes-before.Bytes < int64(len(payload)) {
			t.Fatalf("route monitor lost the transfer or mistook loopback for a physical LAN: %v", err)
		}
		t.Logf("phase=%s selected=%s observed=%s engine=%s wire=%d seconds=%.3f sha256=%x", phase, route, path, c.Type, sent, elapsed.Seconds(), want)
	}
	transfer("A", "native", native, "tcp")
	if err := network.SetRoute(ctx, a.Manager, b.ID, "tailnet"); err == nil {
		t.Fatal("unbound route accepted")
	}
	if err := os.MkdirAll(network.root, 0700); err != nil {
		t.Fatal(err)
	}
	entry := binding{Scope: nodeScope{Self: "local", Tailnet: "test"}, Node: "remote"}
	if err := network.saveBinding(b.ID, &entry); err != nil {
		t.Fatal(err)
	}
	if err := network.SetRoute(ctx, a.Manager, b.ID, "tailnet"); err == nil || network.SelectedRoute(b.ID) != "native" {
		t.Fatal("offline route changed native policy")
	}
	endpoint := attachTestRelay(t, network, b.ID, native)
	if err := network.SetRoute(ctx, a.Manager, b.ID, "tailnet"); err != nil {
		t.Fatal(err)
	}
	if reloaded := New(a.State); reloaded.SelectedRoute(b.ID) != "tailnet" || reloaded.bindings[b.ID].Node != "remote" {
		t.Fatal("missing route after reload")
	}
	transfer("B", "tailnet", endpoint, "tailnet")
	if err := network.SetRoute(ctx, a.Manager, b.ID, "native"); err != nil {
		t.Fatal(err)
	}
	addresses, paused, err := a.PeerRouting(ctx, b.ID)
	if err != nil || paused || !slices.Equal(addresses, []string{b.Address}) || New(a.State).SelectedRoute(b.ID) != "native" {
		t.Fatal("native address or selection was not restored")
	}
	transfer("C", "native", native, "tcp")
}
