package shareinvite

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"synccat/agent/internal/syncthing"
)

// Only the initial selection, consent and Tailnet ownership are simulated.
// Exercise the original TLS exchange and the real signed claim, not a new port.
func TestScopedInviteGrant(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set pinned SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION")
	}
	ctx := t.Context()
	a, from := testNode(t, binary)
	b, to := testNode(t, binary)
	connectInviteTailnet(t, from, to)
	observeInviteGeneration(from, "100.64.0.2")
	observeInviteGeneration(to, "100.64.0.1")
	src, dst := t.TempDir(), t.TempDir()
	added, err := a.Action(ctx, syncthing.Request{Action: "add_space", Path: src})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	id, _, err := b.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := a.InviteSpace(ctx, folder)
	if err != nil {
		t.Fatal(err)
	}
	to.tailnet.Bind = func(ctx context.Context, node *syncthing.Manager, device string, _ netip.Addr, added bool) error {
		if !added {
			return nil
		}
		return node.WritePeerRouting(ctx, device, []string{"tcp://127.0.0.1:" + strconv.Itoa(int(port))}, nil)
	}
	_, pair, err := a.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listener, _, err := from.tailnet.Listen(ctx, "0")
	if err != nil {
		t.Fatal(err)
	}
	server := from.invitationServer(ctx, pair, true)
	defer server.Close()
	go func() { _ = server.ServeTLS(listener, "", "") }()
	var allowed atomic.Bool
	target := &audience{endpoint: endpoint{Pinned: true, Origin: "https://100.64.0.1:22002"}, device: id, verify: func(_ context.Context, addr netip.Addr, device string) bool {
		return allowed.Load() && addr.String() == "100.64.0.2" && device == id
	}}
	create := Request{Mode: "sendreceive", FolderID: folder}
	issued, err := from.createFor(ctx, create, target)
	if err != nil {
		t.Fatal(err)
	}
	if from.wire != nil {
		t.Fatal("unexpected LAN listener")
	}
	packet, err := parseLink(issued.Link)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := decodeToken(packet.Token)
	if _, err := from.redeem(ctx, digest, "inspect", claim{}, netip.Addr{}); !errors.Is(err, errProof) {
		t.Fatal("disclosed to another network")
	}
	join := Request{Action: "join", Link: issued.Link, Path: dst}
	if _, err := to.join(ctx, join); err == nil {
		t.Fatal("unverified recipient")
	}
	allowed.Store(true)
	if _, err := to.Command(ctx, Request{Action: "inspect", Link: issued.Link}); err != nil {
		t.Fatal(err)
	}
	if _, err := from.Command(ctx, Request{Action: "revoke", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	if _, err := to.join(ctx, join); err == nil {
		t.Fatal("revocation")
	}
	wrong := *target
	wrong.device = "other"
	wrong.verify = func(context.Context, netip.Addr, string) bool { return true }
	issued, err = from.createFor(ctx, create, &wrong)
	if err != nil {
		t.Fatal(err)
	}
	join.Link = issued.Link
	if _, err := to.join(ctx, join); err == nil {
		t.Fatal("wrong signed device")
	}
	issued, err = from.createFor(ctx, create, target)
	if err != nil {
		t.Fatal(err)
	}
	join.Link = issued.Link
	blocker := filepath.Join(dst, "existing")
	if err = os.WriteFile(blocker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := to.join(ctx, join); err == nil {
		t.Fatal("nonempty destination")
	}
	if len(a.Snapshot(ctx).Devices) > 0 || len(b.Snapshot(ctx).Devices) > 0 {
		t.Fatal("premature pairing")
	}
	if err = os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got, e := to.join(ctx, join); e != nil || got != folder {
			t.Fatalf("authorized retry: %s %v", got, e)
		}
	}
	passFile(t, ctx, src, dst, "scoped.txt", func() {
		_, e := a.Action(ctx, syncthing.Request{Action: "scan", ID: folder})
		if e != nil {
			t.Fatal(e)
		}
	})
}
