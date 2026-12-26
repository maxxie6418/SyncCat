package shareinvite

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

// Three independent engine identities. The Tailnet listener and dialers are
// loopback fixtures. All calls go through the same command path as the UI.
func TestLinkInvitationRules(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION")
	}
	source, sender := inviteNode(t, binary, "127.0.0.1")
	_, first := inviteNode(t, binary, "127.0.0.1")
	_, second := inviteNode(t, binary, "127.0.0.1")
	connectInviteTailnet(t, sender, first)
	second.tailnet.Dialer = first.tailnet.Dialer
	for _, receiver := range []*Service{first, second} {
		// No real Tailnet route should be installed for the test address.
		receiver.tailnet.Bind = func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error { return nil }
	}
	added, err := source.Action(t.Context(), syncthing.Request{Action: "add_space", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	const pin = "0007"
	create := Request{Action: "create", FolderID: folder, Channel: channelTS, Mode: "sendreceive", Password: pin}
	issue := func(t *testing.T) Created {
		t.Helper()
		v, err := sender.Command(t.Context(), create)
		if err != nil {
			t.Fatal(err)
		}
		return v.(Created)
	}
	inspect := func(t *testing.T, receiver *Service, link, password string, want error) {
		t.Helper()
		v, err := receiver.Command(t.Context(), Request{Action: "inspect", Link: link, Password: password})
		if !errors.Is(err, want) {
			t.Fatalf("inspect returned %v, want %v", err, want)
		}
		if err == nil {
			info := v.(Info)
			if info.FolderID != folder || !info.SourceOnline || !info.Password || info.Mode != create.Mode {
				t.Fatal("incorrect invitation preview")
			}
		}
	}
	setClock := func(now time.Time) {
		sender.mu.Lock()
		defer sender.mu.Unlock()
		sender.now = func() time.Time { return now }
	}

	t.Run("independent links and cumulative errors", func(t *testing.T) {
		now := time.Now().UTC()
		setClock(now)
		var links [66]Created
		seen := make(map[string]bool)
		for i := range links {
			links[i] = issue(t)
			packet, err := parseLink(links[i].Link)
			if err != nil || seen[packet.Token] || !links[i].Expires.Equal(now.Add(2*time.Hour)) {
				t.Fatalf("invalid, duplicate or incorrectly timed link at index %d", i)
			}
			seen[packet.Token] = true
		}
		sender.mu.Lock()
		count := len(sender.links)
		sender.mu.Unlock()
		if count != len(links) {
			t.Fatalf("retained %d links, want %d", count, len(links))
		}
		oldest, latest := links[0].Link, links[len(links)-1].Link
		for _, malformed := range []string{"", "007", "00007", " 007", "０００７", "00a7"} {
			req := create
			req.Password = malformed
			if _, err := sender.Command(t.Context(), req); !errors.Is(err, errPINFormat) {
				t.Fatalf("invalid PIN during creation returned %v", err)
			}
			inspect(t, first, oldest, malformed, errPINFormat)
		}
		inspect(t, first, oldest, pin, nil)
		join := Request{Action: "join", Link: oldest, Password: "0008", Path: t.TempDir()}
		if _, err := first.Command(t.Context(), join); !errors.Is(err, errPassword) {
			t.Fatalf("wrong PIN after valid preview returned %v", err)
		}
		for range 3 {
			inspect(t, second, oldest, "0008", errPassword)
			inspect(t, first, oldest, pin, nil)
		}
		inspect(t, second, latest, "0008", errPassword)
		inspect(t, first, oldest, "0008", errLimited)
		join.Password = pin
		if _, err := first.Command(t.Context(), join); !errors.Is(err, errExpired) {
			t.Fatalf("previously previewed link survived fifth error: %v", err)
		}
		inspect(t, second, latest, pin, nil)
		if _, err := sender.Command(t.Context(), Request{Action: "revoke", FolderID: folder}); err != nil {
			t.Fatal(err)
		}
		join.Link = latest
		if _, err := second.Command(t.Context(), join); !errors.Is(err, errExpired) {
			t.Fatalf("revoked preview returned %v", err)
		}
		inspect(t, first, links[1].Link, pin, errExpired)
	})

	t.Run("expiry is checked again at confirmation", func(t *testing.T) {
		early := issue(t)
		setClock(early.Expires.Add(-time.Minute))
		late := issue(t)
		inspect(t, first, early.Link, pin, nil)
		setClock(early.Expires)
		join := Request{Action: "join", Link: early.Link, Password: pin, Path: t.TempDir()}
		if _, err := first.Command(t.Context(), join); !errors.Is(err, errExpired) {
			t.Fatalf("confirmation at expiry returned %v", err)
		}
		inspect(t, first, late.Link, pin, nil)
		if len(source.Snapshot(t.Context()).Devices) != 0 || len(first.manager.Snapshot(t.Context()).Spaces) != 0 {
			t.Fatal("preview or rejected confirmation registered an invitation")
		}
	})

	t.Run("one concurrent winner and no rejoin after removal", func(t *testing.T) {
		ctx := t.Context()
		link := issue(t).Link
		peers := []*Service{first, second}
		type result struct {
			receiver *Service
			value    any
			err      error
		}
		start := make(chan struct{})
		results := make(chan result, len(peers))
		for _, peer := range peers {
			inspect(t, peer, link, pin, nil)
		}
		for _, peer := range peers {
			req := Request{Action: "join", Link: link, Password: pin, Path: t.TempDir()}
			go func() {
				<-start
				v, err := peer.Command(ctx, req)
				results <- result{peer, v, err}
			}()
		}
		close(start)
		winner, loser := <-results, <-results
		if winner.err != nil {
			winner, loser = loser, winner
		}
		if winner.err != nil || winner.value != folder || !errors.Is(loser.err, errUsed) {
			t.Fatalf("expected one grant and one rejection, got %v and %v", winner.err, loser.err)
		}
		snapshot := source.Snapshot(ctx)
		if len(snapshot.Devices) != 1 || len(snapshot.Spaces) != 1 || len(snapshot.Spaces[0].Peers) != 1 ||
			len(winner.receiver.manager.Snapshot(ctx).Spaces) != 1 || len(loser.receiver.manager.Snapshot(ctx).Spaces) != 0 {
			t.Fatal("unexpected engine membership after concurrent claims")
		}
		receiver := winner.receiver
		if _, err := receiver.manager.Action(ctx, syncthing.Request{Action: "remove_space", ID: folder}); err != nil {
			t.Fatal(err)
		}
		inspect(t, receiver, link, pin, errUsed)
		replay := Request{Action: "join", Link: link, Password: pin, Path: t.TempDir()}
		if _, err := receiver.Command(ctx, replay); !errors.Is(err, errUsed) || len(receiver.manager.Snapshot(ctx).Spaces) != 0 {
			t.Fatalf("used invitation retried after local removal: %v", err)
		}
		// With no in-memory receipt the same identity still cannot start over.
		fresh := New(receiver.manager, receiver.gate, "", "", receiver.tailnet)
		t.Cleanup(fresh.Close)
		inspect(t, fresh, link, pin, errUsed)
	})
}
