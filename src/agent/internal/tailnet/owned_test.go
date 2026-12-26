package tailnet

import (
	"net/netip"
	"testing"
	"time"

	"tailscale.com/tailcfg"
	"tailscale.com/types/views"
)

func TestOwnedTargets(t *testing.T) {
	ctx := t.Context()
	f := newIdentityFixture(t)
	f.status.User = map[tailcfg.UserID]tailcfg.UserProfile{1: {ID: 1}, 2: {ID: 2}}
	f.peer.UserID = 1
	f.status.Self.UserID = 1
	list := func(want int) []OwnedTarget {
		f.publish(t)
		result, err := f.OwnedTargets(ctx)
		if err != nil || len(result) != want {
			t.Fatalf("targets=%d want=%d err=%v", len(result), want, err)
		}
		return result
	}
	target := list(1)[0]
	addr := f.peer.TailscaleIPs[0]
	if !f.VerifyOwnedTarget(ctx, target, addr, "device") {
		t.Fatal("eligible")
	}
	f.peer.UserID = 2
	list(0)
	f.status.Self.UserID = 2
	list(1)
	if f.VerifyOwnedTarget(ctx, target, addr, "device") {
		t.Fatal("owner changed")
	}
	f.peer.UserID = 0
	list(0)
	f.peer.UserID = 2
	f.peer.ShareeNode = true
	list(0)
	f.peer.ShareeNode = false
	tags := views.SliceOf([]string{"tag:server"})
	f.peer.Tags = &tags
	list(0)
	f.peer.Tags = nil
	f.peer.Online = false
	list(0)
	f.peer.Online = true
	f.status.Self.Tags = &tags
	list(0)
	f.status.Self.Tags = nil
	delete(f.status.User, 2)
	list(0)
	f.status.User[2] = tailcfg.UserProfile{ID: 2}
	target = list(1)[0]
	f.autoBlocked = map[string]bool{"device": true}
	if f.VerifyOwnedTarget(ctx, target, addr, "device") {
		t.Fatal("manual block")
	}
	f.bindings = map[string]binding{"existing": {Scope: nodeScope{Self: "local", Tailnet: "network"}, Node: "remote"}}
	list(0)
	if !f.VerifyOwnedTarget(ctx, target, addr, "existing") || f.VerifyOwnedTarget(ctx, target, addr, "other") {
		t.Fatal("bound recipient retry")
	}
}

func TestOwnedTargetRevalidation(t *testing.T) {
	for _, change := range []string{"scope", "key expired", "self expired", "same IP different node", "new IP", "owner missing", "alternate sharer", "no longer visible"} {
		t.Run(change, func(t *testing.T) {
			f := newIdentityFixture(t)
			f.status.User = map[tailcfg.UserID]tailcfg.UserProfile{1: {ID: 1}}
			f.peer.UserID = 1
			f.status.Self.UserID = 1
			f.publish(t)
			before, err := f.OwnedTargets(t.Context())
			if err != nil || len(before) != 1 {
				t.Fatal("no initial candidate")
			}
			addr := f.peer.TailscaleIPs[0]
			past := time.Now().Add(-time.Minute)
			switch change {
			case "scope":
				f.status.CurrentTailnet.StableID = "other"
			case "key expired":
				f.peer.KeyExpiry = &past
			case "self expired":
				f.status.Self.KeyExpiry = &past
			case "same IP different node":
				f.peer.ID = "other"
			case "new IP":
				f.peer.TailscaleIPs = []netip.Addr{netip.MustParseAddr("100.64.0.9")}
			case "owner missing":
				f.status.User = nil
			case "alternate sharer":
				f.peer.AltSharerUserID = 2
			case "no longer visible":
				f.peer.InNetworkMap = false
			}
			f.publish(t)
			if f.VerifyOwnedTarget(t.Context(), before[0], addr, "device") || len(f.bindings) != 0 {
				t.Fatal("stale candidate accepted")
			}
		})
	}
}
