package shareinvite

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

// Exercise the real pinned invite TLS exchange on loopback. Only the Tailnet
// listener, dialer and binding callbacks are simulated.
type inviteListener struct{ net.Listener }
type inviteConn struct {
	net.Conn
	peer string
}

func (l inviteListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return inviteConn{c, "100.64.0.2"}, nil
}

func (c inviteConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP(c.peer), Port: 40000}
}

func connectInviteTailnet(t *testing.T, sender, receiving *Service) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	sender.tailnet.Listen = func(context.Context, string) (net.Listener, netip.Addr, error) {
		return inviteListener{listener}, netip.MustParseAddr("100.64.0.1"), nil
	}
	receiving.tailnet.Dialer = func(context.Context) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, listener.Addr().String())
			if err != nil {
				return nil, err
			}
			return inviteConn{conn, "100.64.0.1"}, nil
		}
	}
}

type inviteGeneration struct{}

func observeInviteGeneration(s *Service, peer string) *atomic.Int32 {
	var generation atomic.Int32
	s.tailnet.Capture = func(context.Context, bool) func(context.Context, netip.Addr) context.Context {
		return func(ctx context.Context, ip netip.Addr) context.Context {
			return context.WithValue(ctx, inviteGeneration{}, generation.Load())
		}
	}
	s.tailnet.Verify = func(ctx context.Context, ip netip.Addr) bool {
		return ip.String() == peer && ctx.Value(inviteGeneration{}) == generation.Load()
	}
	return &generation
}

func TestInviteRetriesFailedBinding(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION for real synchronization")
	}
	ctx := t.Context()
	source, sender := testNode(t, binary)
	receiver, receiving := testNode(t, binary)
	connectInviteTailnet(t, sender, receiving)
	senderLogin := observeInviteGeneration(sender, "100.64.0.2")
	receiverLogin := observeInviteGeneration(receiving, "100.64.0.1")
	validSender := sender.tailnet.Verify
	sender.tailnet.Verify = func(ctx context.Context, ip netip.Addr) bool {
		senderLogin.CompareAndSwap(0, 1) // Change login only on the first claim.
		return validSender(ctx, ip)
	}
	from, to := t.TempDir(), t.TempDir()
	created, err := source.Action(ctx, syncthing.Request{Action: "add_space", Path: from})
	if err != nil {
		t.Fatal(err)
	}
	folder := created.(syncthing.AddSpaceResult).SpaceID
	_, port, err := source.InviteSpace(ctx, folder)
	if err != nil || port == 0 {
		t.Fatalf("source listener: %v", err)
	}
	var sent, received atomic.Int32
	failure := errors.New("first binding attempt failed")
	sender.tailnet.Bind = func(_ context.Context, _ *syncthing.Manager, _ string, _ netip.Addr, added bool) error {
		if added && sent.Add(1) == 1 {
			return failure
		}
		return nil
	}
	address := []string{"tcp://127.0.0.1:" + strconv.Itoa(int(port))}
	receiving.tailnet.Bind = func(ctx context.Context, node *syncthing.Manager, device string, _ netip.Addr, added bool) error {
		if !added {
			return nil
		}
		if received.Add(1) == 1 {
			return failure
		}
		return node.WritePeerRouting(ctx, device, address, nil)
	}
	create := Request{Action: "create", Channel: channelTS, Password: "0007", FolderID: folder, Mode: "sendreceive"}
	invite, err := sender.create(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	join := Request{Action: "join", Password: "0007", Link: invite.Link, Path: to}
	if _, err := receiving.join(ctx, join); !errors.Is(err, errNetwork) || sent.Load() != 0 || len(source.Snapshot(ctx).Devices) != 0 {
		t.Fatalf("a stale incoming connection authorized a peer: %v", err)
	}
	if _, err := receiving.join(ctx, join); !errors.Is(err, errNetwork) || sent.Load() != 1 {
		t.Fatalf("sender initial binding did not fail as injected: %v", err)
	} else {
		expectFailure(t, err, "claim", "sender", channelTS)
	}
	// The same signed claim arriving over LAN has no authenticated Tailnet IP.
	// It must leave the sender's original binding pending for a later retry.
	remote, err := receiving.remote(ctx, join.Link)
	if err != nil {
		t.Fatal(err)
	}
	device, pair, err := receiver.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	proof := claim{Operation: "claim", Attempt: randomID(), Password: "0007", Token: remote.link.Token, Device: device, Certificate: pair.Certificate[0]}
	if err := proof.sign(remote.link.Issuer, pair); err != nil {
		t.Fatal(err)
	}
	token, _ := decodeToken(proof.Token)
	if _, err := sender.redeem(ctx, token, "claim", proof, netip.Addr{}); !errors.Is(err, errNetwork) || sent.Load() != 1 {
		t.Errorf("LAN retry finished a pending Tailnet binding: %v", err)
	}
	validReceiver := receiving.tailnet.Verify
	receiving.tailnet.Verify = func(ctx context.Context, ip netip.Addr) bool {
		if sent.Load() == 2 {
			receiverLogin.Add(1) // A new local login after the grant, before registration.
		}
		return validReceiver(ctx, ip)
	}
	if _, err := receiving.join(ctx, join); !errors.Is(err, errNetwork) || received.Load() != 0 || len(receiver.Snapshot(ctx).Devices) != 0 {
		t.Fatalf("an obsolete outgoing dialer registered a peer: %v", err)
	} else {
		expectFailure(t, err, "local_join", "tailnet", channelTS)
	}
	receiving.tailnet.Verify = validReceiver
	if _, err := receiving.join(ctx, join); !errors.Is(err, failure) || received.Load() != 1 {
		t.Fatalf("receiver initial binding did not fail as injected: %v", err)
	} else {
		expectFailure(t, err, "bind", "binding", channelTS)
	}
	for range 2 {
		if got, err := receiving.join(ctx, join); err != nil || got != folder {
			t.Fatalf("retry: %v", err)
		}
	}
	if sent.Load() != 2 || received.Load() != 2 {
		t.Fatalf("expected one failure and one binding per side, got sender=%d receiver=%d", sent.Load(), received.Load())
	}
	issuer, _, err := source.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checkReceiver := func(want []string) {
		t.Helper()
		addresses, paused, err := receiver.PeerRouting(ctx, issuer)
		if err != nil || paused || !slices.Equal(addresses, want) {
			t.Fatalf("receiver binding not retained: %v", err)
		}
		if snapshot := receiver.Snapshot(ctx); len(snapshot.Spaces) != 1 || len(snapshot.Devices) != 1 {
			t.Fatal("retry duplicated device or space")
		}
	}
	checkReceiver(address)
	passFile(t, ctx, from, to, "after-retry.txt", func() {
		if err := sender.Local(ctx, func() error {
			_, err := source.Action(ctx, syncthing.Request{Action: "scan", ID: folder})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
	// A later invitation for an already paired device must leave its policy intact.
	custom := append(slices.Clone(address), "dynamic")
	if err := receiver.WritePeerRouting(ctx, issuer, custom, nil); err != nil {
		t.Fatal(err)
	}
	next, err := sender.create(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	join.Link = next.Link
	if _, err := receiving.join(ctx, join); err != nil {
		t.Fatal(err)
	}
	checkReceiver(custom)
	if sent.Load() != 2 || received.Load() != 2 {
		t.Fatal("rebound a previously paired device")
	}
	_, other := testNode(t, binary)
	other.tailnet.Dialer = receiving.tailnet.Dialer
	join.Path = t.TempDir()
	if _, err := other.join(ctx, join); !errors.Is(err, errUsed) {
		t.Fatalf("another device reused a claimed invitation: %v", err)
	}
	sender.mu.Lock()
	sender.now = func() time.Time { return next.Expires }
	sender.mu.Unlock()
	join.Path = to
	if _, err := receiving.join(ctx, join); !errors.Is(err, errExpired) {
		t.Fatalf("expired retry: %v", err)
	}
}

func TestInviteRetryHonorsRemovedGrant(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION for real synchronization")
	}
	ctx := t.Context()
	source, sender := testNode(t, binary)
	receiver, receiving := testNode(t, binary)
	connectInviteTailnet(t, sender, receiving)
	created, err := source.Action(ctx, syncthing.Request{Action: "add_space", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	folder := created.(syncthing.AddSpaceResult).SpaceID
	peer, _, err := receiver.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	newJoin := func() Request {
		t.Helper()
		invite, err := sender.create(ctx, Request{Action: "create", Channel: channelTS, Password: "0007", FolderID: folder, Mode: "sendreceive"})
		if err != nil {
			t.Fatal(err)
		}
		return Request{Action: "join", Password: "0007", Link: invite.Link, Path: t.TempDir()}
	}
	failure := errors.New("binding failed")
	var sent, received atomic.Int32
	var allowSender atomic.Bool
	sender.tailnet.Bind = func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error {
		sent.Add(1)
		if allowSender.Load() {
			return nil
		}
		return failure
	}
	receiving.tailnet.Bind = func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error {
		received.Add(1)
		return failure
	}
	issuer, _, err := source.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remove := func(node *syncthing.Manager, action, device string) {
		t.Helper()
		if _, err := node.Action(ctx, syncthing.Request{Action: action, ID: folder, DeviceID: device}); err != nil {
			t.Fatal(err)
		}
	}
	for _, senderComplete := range []bool{false, true} {
		allowSender.Store(senderComplete)
		for _, action := range []string{"stop_sharing", "remove_device"} {
			join := newJoin()
			wantSent, wantReceived, wantError := sent.Load()+1, received.Load(), errNetwork
			if senderComplete {
				wantReceived++
				wantError = failure
			}
			if _, err := receiving.join(ctx, join); !errors.Is(err, wantError) || sent.Load() != wantSent || received.Load() != wantReceived {
				t.Fatalf("%s: binding did not fail as injected (sender complete=%t): %v", action, senderComplete, err)
			}
			remove(source, action, peer)
			if _, err := receiving.join(ctx, join); !errors.Is(err, errExpired) || sent.Load() != wantSent || received.Load() != wantReceived {
				t.Errorf("%s: removed grant retried (sender complete=%t): %v, bindings=%d/%d", action, senderComplete, err, sent.Load(), received.Load())
			}
			snapshot := source.Snapshot(ctx)
			if len(snapshot.Spaces) != 1 || len(snapshot.Spaces[0].Peers) != 0 || action == "remove_device" && len(snapshot.Devices) != 0 {
				t.Errorf("%s: retry restored a removed device or share", action)
			}
			remove(source, "remove_device", peer)
			if senderComplete {
				remove(receiver, "remove_space", "")
				remove(receiver, "remove_device", issuer)
			}
		}
	}

	// A pending receiver binding must not register a detached folder again.
	allowSender.Store(true)
	join := newJoin()
	wantReceived := received.Load() + 1
	if _, err := receiving.join(ctx, join); !errors.Is(err, failure) || received.Load() != wantReceived {
		t.Fatalf("receiver binding did not fail as injected: %v", err)
	}
	remove(receiver, "remove_space", "")
	join.Path = t.TempDir()
	if _, err := receiving.join(ctx, join); !errors.Is(err, errExpired) || received.Load() != wantReceived || len(receiver.Snapshot(ctx).Spaces) != 0 {
		t.Fatalf("receiver retried a removed grant: %v, bindings=%d", err, received.Load())
	}
}
