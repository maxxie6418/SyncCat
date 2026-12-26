//go:build synccat_integration

package shareinvite

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func awaitInvite(t *testing.T, s *Service, request Request) (any, error) {
	t.Helper()
	result, err := s.Command(t.Context(), request)
	if err != nil {
		return nil, err
	}
	task, ok := result.(*asyncInvite)
	if !ok {
		t.Fatal("expected pending invitation")
	}
	for {
		select {
		case <-t.Context().Done():
			return nil, t.Context().Err()
		case <-time.After(200 * time.Millisecond):
		}
		result, err = s.Command(t.Context(), Request{Action: "poll", PendingID: task.PendingID})
		if _, ok := result.(*asyncInvite); !ok || err != nil {
			return result, err
		}
	}
}

func TestInspectProgressOverLoopback(t *testing.T) {
	syncthing.OptInSync(t)
	ctx := t.Context()
	start := func() (*Service, *syncthing.InviteBridge) {
		t.Helper()
		node := syncthing.NewLoopbackPeer(t, false)
		s := New(node.Manager, make(chan struct{}, 1), "", "", Tailnet{})
		t.Cleanup(s.Close)
		engine, err := node.NewIsolatedInviteBridge(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.runBridge(engine); err != nil {
			t.Fatal(err)
		}
		return s, engine
	}
	send, source := start()
	receive, client := start()
	added, err := send.manager.Action(ctx, syncthing.Request{Action: "add_space", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	issued, err := send.create(ctx, Request{Action: "create", Channel: channelST, Password: "0007", Mode: "sendreceive", FolderID: folder})
	if err != nil {
		t.Fatal(err)
	}
	// Let the isolated transports talk, but hold the sender's main gate
	// so the PIN verification cannot return a final answer yet.
	send.gate <- struct{}{}
	defer func() { <-send.gate }()
	if err := client.ConnectAt(ctx, source.ID(), []string{source.Address()}); err != nil {
		t.Fatal(err)
	}
	result, err := receive.Command(ctx, Request{Action: "inspect", Link: issued.Link, Password: "0007"})
	if err != nil {
		t.Fatal(err)
	}
	first := result.(*asyncInvite)
	if first.Phase != "connecting" {
		t.Fatal("configuring the transport was mistaken for a connection")
	}
	poll := Request{Action: "poll", PendingID: first.PendingID}
	syncthing.AwaitLoopback(t, "connected verification request", 30*time.Second, 100*time.Millisecond, func() bool {
		value, err := receive.Command(ctx, poll)
		pending, ok := value.(*asyncInvite)
		if err != nil || !ok || pending.PendingID != poll.PendingID {
			t.Fatal("verification completed without a reply", err)
		}
		return pending.Phase == "verifying"
	})
	if _, err := receive.Command(ctx, Request{Action: "cancel_inspect", PendingID: first.PendingID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first.done:
	case <-time.After(6 * time.Second):
		t.Fatal("cancellation during verification did not release the worker")
	}
	if _, err := receive.Command(ctx, poll); err == nil {
		t.Fatal("cancelled inspection still visible")
	}
	if _, pending, err := client.PollWithConnections(ctx, false); err != nil || len(pending) != 0 {
		t.Fatal("cancelled inspection remained published", err)
	}
}

func TestRetiredBridgeDropsOnlyItsOwnLinks(t *testing.T) {
	syncthing.OptInSync(t)
	parent := syncthing.NewLoopbackPeer(t, false)
	s := New(parent.Manager, make(chan struct{}, 1), "", "", Tailnet{})
	t.Cleanup(s.Close)
	ctx := t.Context()
	folder := parent.Do(t, syncthing.Request{Action: "add_space", Path: t.TempDir()}).(syncthing.AddSpaceResult).SpaceID
	engine, err := parent.NewIsolatedInviteBridge(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.runBridge(engine)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := s.create(ctx, Request{Action: "create", Channel: channelST, Password: "0007", Mode: "sendreceive", FolderID: folder})
	if err != nil {
		t.Fatal(err)
	}
	packet, err := parseLink(issued.Link)
	if err != nil {
		t.Fatal(err)
	}
	token, ok := decodeToken(packet.Token)
	if !ok {
		t.Fatal("missing invitation token")
	}
	other := &syncthing.InviteBridge{}
	if _, err := s.redeemVia(ctx, token, "inspect", claim{}, netip.Addr{}, other); !errors.Is(err, errNetwork) {
		t.Fatalf("replayed on replacement: %v", err)
	}
	s.mu.Lock()
	s.links[[32]byte{1}] = &record{info: Info{Channel: channelLAN, Expires: issued.Expires}}
	s.links[[32]byte{2}] = &record{bridge: other, info: Info{Channel: channelST, Expires: issued.Expires}}
	s.mu.Unlock()
	engine.Close()
	select {
	case <-b.done:
	case <-time.After(8 * time.Second):
		t.Fatal("bridge worker did not exit")
	}
	if _, err := s.redeemVia(ctx, token, "inspect", claim{}, netip.Addr{}, engine); !errors.Is(err, errExpired) {
		t.Fatalf("retired link: %v", err)
	}
	if len(s.links) != 2 || s.links[[32]byte{1}] == nil || s.links[[32]byte{2}] == nil {
		t.Fatal("unrelated links were removed")
	}
}

// Force all four Syncthing instances through a private loopback relay. No
// public discovery, LAN broadcasts, NAT or direct TCP listeners are used.
func TestInviteOverPrivateRelay(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION")
	}
	relay := privateRelay(t)
	var queries sync.Map
	lookup := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("device")
		if r.Method != "GET" || len(id) != 63 {
			http.Error(w, "invalid lookup", http.StatusBadRequest)
			return
		}
		queries.Store(id, true)
		_ = json.NewEncoder(w).Encode(map[string][]string{"addresses": {relay}})
	}))
	t.Cleanup(lookup.Close)
	discovery := lookup.URL + "/?noannounce&insecure"
	ctx := t.Context()
	a, send := configuredInviteNode(t, binary, "127.0.0.1", relay, discovery)
	b, receive := configuredInviteNode(t, binary, "127.0.0.1", relay, discovery)
	for _, s := range []*Service{send, receive} {
		engine, err := s.manager.NewDiscoveryTestBridge(ctx, relay, discovery)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.runBridge(engine); err != nil {
			t.Fatal(err)
		}
	}
	src, dst := t.TempDir(), t.TempDir()
	added, err := a.Action(ctx, syncthing.Request{Action: "add_space", Path: src})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	create := Request{Action: "create", Password: "0007", Mode: "sendreceive", Channel: channelST, FolderID: folder}
	issued, err := send.create(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := parseLink(issued.Link)
	if err != nil || len(packet.Endpoints) != 0 || packet.Channel != channelST || send.wire != nil || send.tailWire != nil {
		t.Fatal("not isolated")
	}
	// Even if the source has retired its temporary identity, a stale link
	// must report expiry immediately, without starting discovery or polling.
	stale := New(nil, make(chan struct{}, 1), "", "", Tailnet{})
	t.Cleanup(stale.Close)
	stale.now = func() time.Time { return issued.Expires }
	for _, action := range []string{"inspect", "join"} {
		if _, err := stale.Command(ctx, Request{Action: action, Link: issued.Link, Password: create.Password}); !errors.Is(err, errExpired) {
			t.Fatalf("offline expiry for %s: %v", action, err)
		} else {
			expectFailure(t, err, "link", "expired", channelST)
		}
	}
	if _, err := receive.Command(ctx, Request{Action: "inspect", Link: issued.Link, Password: "7"}); !errors.Is(err, errPINFormat) {
		t.Fatal("invalid code format accepted")
	} else {
		expectFailure(t, err, "link", "invalid_pin", channelST)
	}
	if _, err := awaitInvite(t, receive, Request{Action: "join", Link: issued.Link, Password: create.Password}); err == nil {
		t.Fatal("joined without preview")
	} else {
		expectFailure(t, err, "verify", "preview_required", channelST)
	}
	extended := packet
	extended.Expires = issued.Expires.Add(time.Hour)
	changed, err := json.Marshal(extended)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseLink(prefix + base64.RawURLEncoding.EncodeToString(changed)); err == nil {
		t.Fatal("accepted a modified expiry time")
	}
	// Substitution of a different, well-formed invitation key must be caught
	// before sending even a preview or trying to contact a replacement route.
	other, err := inviteKEM.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	packet.BridgeKey = other.PublicKey().Bytes()
	modified, err := json.Marshal(packet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseLink(prefix + base64.RawURLEncoding.EncodeToString(modified)); err == nil {
		t.Fatal("modified invitation accepted")
	} else {
		expectFailure(t, err, "link", "proof", "unknown")
	}

	spare, err := send.create(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Action: "inspect", Link: spare.Link, Password: "0006"}
	for i, want := range []error{errPassword, errPassword, errPassword, errPassword, errLimited} {
		if _, err := awaitInvite(t, receive, request); !errors.Is(err, want) {
			t.Fatalf("PIN submission %d: %v", i+1, err)
		} else if i == 4 {
			expectFailure(t, err, "verify", "limited", channelST)
		} else {
			expectFailure(t, err, "verify", "wrong_pin", channelST)
		}
	}
	request.Password = create.Password
	if _, err := awaitInvite(t, receive, request); !errors.Is(err, errExpired) {
		t.Fatalf("PIN limit: %v", err)
	}
	t.Log("Exactly five wrong PINs consumed only the second invitation")
	request.Link = issued.Link
	result, err := awaitInvite(t, receive, request)
	if err != nil {
		t.Fatal(err)
	}
	info := result.(Info)
	if !info.SourceOnline || info.SourceDeviceID != packet.Issuer || info.SourceName == "" || info.FolderID != folder {
		t.Fatal("incomplete preview")
	}
	if len(a.Snapshot(ctx).Devices) != 0 || len(b.Snapshot(ctx).Devices) != 0 {
		t.Fatal("unverified or preview peer on main engine")
	}
	t.Log("Correct PIN and verified preview, no user-space authorization yet")
	join := Request{Action: "join", Link: issued.Link, Password: create.Password, Path: dst}
	result, err = awaitInvite(t, receive, join)
	if err != nil || result != folder {
		t.Fatalf("join: %v", err)
	}
	if _, err := awaitInvite(t, receive, request); !errors.Is(err, errUsed) {
		t.Fatalf("consumed link: %v", err)
	}
	if len(a.Snapshot(ctx).Devices) != 1 || len(b.Snapshot(ctx).Devices) != 1 {
		t.Fatal("wrong number of registered peers")
	}
	t.Log("Joined from B only, link consumed, temporary identities excluded")
	if _, ok := queries.Load(packet.BridgeID); !ok {
		t.Fatal("invitation bypassed discovery")
	}
	transfer := func(from, to string, node *syncthing.Manager, file string) {
		passFile(t, ctx, from, to, file, func() {
			if _, err := node.Action(ctx, syncthing.Request{Action: "scan", ID: folder}); err != nil {
				t.Fatal(err)
			}
		})
	}
	transfer(src, dst, a, "out.txt")
	transfer(dst, src, b, "in.txt")
	bid, _, err := b.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, queriedA := queries.Load(packet.Issuer)
	_, queriedB := queries.Load(bid)
	if !queriedA && !queriedB {
		t.Fatal("no discovery request for real peer")
	}
	t.Log("Verified dynamic lookup and two-way transfer via private relay")
}
