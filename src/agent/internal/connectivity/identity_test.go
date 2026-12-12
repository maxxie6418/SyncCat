package connectivity

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

func TestIdentityScheduleTracksChangesWithoutProbingUnrelatedNodes(t *testing.T) {
	ip := []netip.Addr{netip.MustParseAddr("100.64.0.2")}
	peer := func(node string, online, app bool) tailnet.IdentityPeer {
		return tailnet.IdentityPeer{Node: node, Online: online, IsSyncCat: app, Addresses: ip}
	}
	current := func(name string, candidates bool) *identityRound {
		targets := map[string]string{"A": "manual"}
		if candidates {
			targets["B"] = ""
		}
		return &identityRound{name: name, paired: targets, view: &tailnet.IdentityNetwork{
			Self: "local", Tailnet: "net", Peers: []tailnet.IdentityPeer{
				peer("manual", true, false), peer("app", true, true), peer("offline", false, true), peer("other", true, false),
			},
		}}
	}
	var schedule identitySchedule
	now := time.Now()
	check := func(after time.Duration, r *identityRound, want ...string) {
		t.Helper()
		var got []string
		for _, item := range schedule.due(now.Add(after), r) {
			got = append(got, item.Node)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("at %s got %v, want %v", after, got, want)
		}
	}
	check(0, current("first", false), "manual")
	check(time.Second, current("first", true), "app")
	check(2*time.Second, current("first", true))
	check(3*time.Second, current("renamed", true), "manual")
	check(4*time.Second, current("renamed", false))
	check(5*time.Second, current("renamed", true), "app")
	check(5*time.Second+identityRetry, current("renamed", true), "app")
	check(3*time.Second+identityHeartbeat, current("renamed", false), "manual")
	next := current("renamed", false)
	next.view.Self = "reconnected"
	check(4*time.Second+identityHeartbeat, next, "manual")
}

func TestIdentityRejectsInvalidProfiles(t *testing.T) {
	for _, line := range []string{"{\"name\":\"\xff\"}\n", "{\"name\":\"valid\",\"alias\":\"private\"}\n", "{} {}\n", "{\"name\":\"unfinished\"}"} {
		var p deviceProfile
		if readIdentity(bufio.NewReader(bytes.NewBufferString(line)), &p) == nil {
			t.Fatal("invalid wire profile accepted")
		}
	}
	for _, name := range []string{"", " ", " a", "a\x00b", "a\nb", string(bytes.Repeat([]byte("x"), 81))} {
		if (deviceProfile{Name: name}).valid() {
			t.Error("invalid profile accepted")
		}
	}
}

// Only the Tailnet control plane is simulated. The real engine certificates,
// TLS sessions, local state, pairing, file synchronization and names are real.
type identityTestNetwork struct {
	local, remote, device, bound string
	blocked                      bool
}

func (n *identityTestNetwork) IdentityNetwork(context.Context) (*tailnet.IdentityNetwork, error) {
	return &tailnet.IdentityNetwork{Self: n.local, Tailnet: "test", Peers: []tailnet.IdentityPeer{{Node: n.remote}}}, nil
}
func (n *identityTestNetwork) IdentityTarget(_ *tailnet.IdentityNetwork, id string) (string, bool) {
	return n.bound, !n.blocked && id == n.device
}
func (n *identityTestNetwork) BindIdentity(_ context.Context, view *tailnet.IdentityNetwork, id string, ip netip.Addr) (bool, error) {
	if n.blocked || id != n.device || view.Self != n.local || !ip.IsLoopback() {
		return false, errIdentity
	}
	added := n.bound == ""
	n.bound = n.remote
	return added, nil
}

func awaitIdentity(t *testing.T, stage string, ready func() bool) {
	t.Helper()
	end := time.Now().Add(30 * time.Second)
	for time.Now().Before(end) {
		if ready() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", stage)
}

func identityEngine(t *testing.T) (*syncthing.Manager, string, string) {
	t.Helper()
	root := t.TempDir()
	ctx := t.Context()
	start := func() *syncthing.Manager {
		manager, err := syncthing.New(os.Getenv("SYNCCAT_TEST_ENGINE"), root, "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		if err = manager.Start(ctx); err != nil {
			manager.Close()
			t.Fatal(err)
		}
		return manager
	}
	// Replace only the default ephemeral loopback listener before the first
	// snapshot. This keeps discovery, relays and public listeners disabled.
	start().Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "tcp://" + l.Addr().String()
	l.Close()
	file := filepath.Join(root, "managed-engine", "config.xml")
	raw, err := os.ReadFile(file)
	before := []byte("tcp://127.0.0.1:0")
	if err != nil || bytes.Count(raw, before) != 1 {
		t.Fatal("expected isolated profile")
	}
	if err = os.WriteFile(file, bytes.Replace(raw, before, []byte(address), 1), 0600); err != nil {
		t.Fatal(err)
	}
	m := start()
	t.Cleanup(m.Close)
	awaitIdentity(t, "engine", func() bool { return m.Health(ctx) == nil })
	id, _, err := m.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return m, id, address
}

func TestDeviceIdentityExchange(t *testing.T) {
	if os.Getenv("SYNCCAT_TEST_ENGINE") == "" {
		t.Skip("requires pinned Syncthing")
	}
	ctx := t.Context()
	a, aid, addrA := identityEngine(t)
	b, bid, addrB := identityEngine(t)
	left := &identityTestNetwork{local: "left", remote: "right", device: bid}
	right := &identityTestNetwork{local: "right", remote: "left", device: aid}
	x := identities{a, left, make(chan struct{}, 1)}
	y := identities{b, right, make(chan struct{}, 1)}
	action := func(m *syncthing.Manager, req syncthing.Request) any {
		t.Helper()
		result, err := m.Action(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		return result
	}
	rename := func(m *syncthing.Manager, id, name string) {
		action(m, syncthing.Request{Action: "rename_device", DeviceID: id, Label: name})
	}
	rename(a, aid, "source")
	rename(b, bid, "target")
	if x.snapshot(ctx, nil) != nil {
		t.Fatal("unpaired device eligible for discovery")
	}
	for _, config := range []struct {
		m           *syncthing.Manager
		id, address string
	}{{a, bid, addrB}, {b, aid, addrA}} {
		action(config.m, syncthing.Request{Action: "add_device", DeviceID: config.id})
		if err := config.m.WritePeerRouting(ctx, config.id, []string{config.address}, nil); err != nil {
			t.Fatal(err)
		}
	}
	from, to := t.TempDir(), t.TempDir()
	space := action(a, syncthing.Request{Action: "add_space", Path: from}).(syncthing.AddSpaceResult).SpaceID
	action(a, syncthing.Request{Action: "share_space", DeviceID: bid, ID: space})
	awaitIdentity(t, "invitation", func() bool { return len(b.Snapshot(ctx).Invitations) > 0 })
	action(b, syncthing.Request{Action: "accept_space", DeviceID: aid, ID: space, Path: to})
	one, two := x.snapshot(ctx, nil), y.snapshot(ctx, nil)
	if one == nil || two == nil {
		t.Fatal("missing identity snapshot")
	}
	exchange := func(r1, r2 *identityRound) error {
		t.Helper()
		ip := netip.MustParseAddr("127.0.0.1")
		before, after := net.Pipe()
		server := make(chan error, 1)
		go func() { server <- y.exchange(ctx, r2, after, true, ip, "left") }()
		client := x.exchange(ctx, r1, before, false, ip, "right")
		return errors.Join(client, <-server)
	}
	unrelated := *two
	unrelated.view = &tailnet.IdentityNetwork{Self: "wrong-node", Tailnet: "test"}
	if exchange(one, &unrelated) == nil || left.bound != "" || right.bound != "" {
		t.Fatal("wrong stable node accepted")
	}
	wrongCert := *one
	wrongCert.cert = two.cert
	if exchange(&wrongCert, two) == nil || left.bound != "" || right.bound != "" {
		t.Fatal("unpaired certificate accepted")
	}
	rename(b, aid, "my private alias")
	if err := exchange(one, two); err != nil {
		t.Fatal(err)
	}
	if left.bound != "right" || right.bound != "left" {
		t.Fatal("missing automatic association")
	}
	if addresses, paused, err := a.PeerRouting(ctx, bid); err != nil || paused || !slices.Equal(addresses, []string{addrB}) {
		t.Fatal("automatic association changed sync policy")
	}
	payload := bytes.Repeat([]byte("SyncCat"), 200000)
	if err := os.WriteFile(filepath.Join(from, "sample.bin"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	action(a, syncthing.Request{Action: "scan", ID: space})
	rename(a, aid, "new source")
	if err := exchange(one, two); err != nil {
		t.Fatal(err)
	}
	peer := b.Snapshot(ctx).Devices[0]
	if peer.Name != "my private alias" || peer.ReportedName != "new source" || peer.Alias != "my private alias" {
		t.Fatal("alias and self-reported name not independent")
	}
	if a.Snapshot(ctx).DeviceName != "new source" || a.Snapshot(ctx).Devices[0].Name != "target" {
		t.Fatal("local alias leaked to the sender")
	}
	rename(b, aid, "")
	if b.Snapshot(ctx).Devices[0].Name != "new source" {
		t.Fatal("clearing alias did not reveal latest name")
	}
	awaitIdentity(t, "unchanged file transfer", func() bool {
		raw, err := os.ReadFile(filepath.Join(to, "sample.bin"))
		return err == nil && bytes.Equal(raw, payload)
	})
	rename(a, aid, "not accepted")
	right.blocked = true
	if exchange(one, two) == nil || y.snapshot(ctx, two) != nil || b.Snapshot(ctx).Devices[0].Name != "new source" {
		t.Fatal("manual unbind ignored")
	}
	right.blocked = false
	paused := true
	action(b, syncthing.Request{Action: "set_device_paused", DeviceID: aid, Paused: &paused})
	if exchange(one, two) == nil || y.snapshot(ctx, two) != nil {
		t.Fatal("paused device accepted")
	}
	action(b, syncthing.Request{Action: "remove_device", DeviceID: aid})
	if exchange(one, two) == nil || len(b.Snapshot(ctx).Devices) != 0 {
		t.Fatal("removed device accepted")
	}
}
