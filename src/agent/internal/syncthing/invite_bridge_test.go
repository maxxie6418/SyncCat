package syncthing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInviteBridgeAssemble(t *testing.T) {
	id := strings.Repeat("d", 32)
	first := strings.Repeat("Z", bridgePart)
	offer := InviteOffer{"peer-A", id, first + "b_1-"}
	a := Invitation{DeviceID: offer.Peer, FolderID: offer.fragment(offer.Peer, 0), Label: first}
	b := Invitation{DeviceID: offer.Peer, FolderID: offer.fragment(offer.Peer, 1), Label: "b_1-"}
	peers := map[string]bool{"peer-A": true, "peer-B": true}
	if got := bridgeAssemble([]Invitation{b, a}, peers); !slices.Equal(got, []InviteOffer{offer}) {
		t.Fatal("failed to assemble out of order")
	}
	for _, broken := range []func(*Invitation){
		func(o *Invitation) { o.DeviceID = "peer-B" },
		func(o *Invitation) { o.DeviceID = "peer-B"; o.FolderID = offer.fragment(o.DeviceID, 0) },
		func(o *Invitation) { o.Label = o.Label[:bridgePart-1] },
		func(o *Invitation) { o.Label += "X" },
		func(o *Invitation) { o.Label = o.FolderID },
		func(o *Invitation) { o.Label = o.Label[1:] + "=" },
		func(o *Invitation) { o.FolderID = strings.ToUpper(o.FolderID) },
		func(o *Invitation) { o.FolderID = strings.Replace(o.FolderID, id, "../", 1) },
		func(o *Invitation) { o.FolderID = strings.TrimSuffix(o.FolderID, "02") + "09" },
		func(o *Invitation) { o.FolderID = strings.TrimSuffix(o.FolderID, "02") + "00" },
		func(o *Invitation) { o.FolderID = strings.TrimSuffix(o.FolderID, "02") + "01" },
		func(o *Invitation) { o.Encrypted = true },
		func(o *Invitation) { o.RemoteEncrypted = true },
	} {
		modified := a
		broken(&modified)
		if len(bridgeAssemble([]Invitation{modified, b}, peers)) != 0 {
			t.Fatal("accepted malformed or crossed fragments")
		}
	}
	if len(bridgeAssemble([]Invitation{a, b}, nil)) != 0 || len(bridgeAssemble([]Invitation{b}, peers)) != 0 || len(bridgeAssemble([]Invitation{a, a, b}, peers)) != 0 {
		t.Fatal("accepted offline, partial or duplicated offer")
	}
}

func TestInviteBridgeLimits(t *testing.T) {
	b := &InviteBridge{engine: &Manager{}, peers: map[string]time.Time{"peer": time.Now().Add(time.Minute)}, expires: time.Now().Add(time.Hour)}
	for _, id := range []string{"", "/", "*", strings.Repeat("A", 32), strings.Repeat("f", 33), strings.Repeat("a", 31)} {
		if err := b.Offer(context.Background(), "peer", id, "abc"); !errors.Is(err, errBridgeInvalid) {
			t.Fatal("invalid id")
		}
	}
	for _, label := range []string{"", "abc?", "X\n", "=", strings.Repeat("a", bridgeParts*bridgePart+1)} {
		if err := b.Offer(context.Background(), "peer", strings.Repeat("c", 32), label); !errors.Is(err, errBridgeInvalid) {
			t.Fatal("invalid label")
		}
	}
	for _, addr := range []string{"tcp://127.0.0.1:0", "tcp://127.0.0.1:1234/path", "tcp://127.0.0.1:1234?token", "tcp://localhost:1234", "tcp://192.0.2.1:1234", "tcp://user@127.0.0.1:1234"} {
		if bridgeLoopback(addr, "tcp") {
			t.Fatal("non-test address allowed")
		}
	}
	if !bridgeLoopback("tcp://127.0.0.1:1234", "tcp") {
		t.Fatal("rejected loopback")
	}
	if err := b.ConnectAt(t.Context(), "peer", []string{"tcp://127.0.0.1:1234"}); !errors.Is(err, errBridgeInvalid) {
		t.Fatal("production accepted test address")
	}
}

func TestInviteBridgeListeners(t *testing.T) {
	main := networkOptions{GlobalAnnounceEnabled: true, GlobalAnnounceServers: []string{"default"}, RelaysEnabled: true,
		ListenAddresses: []string{"tcp://:50511", "quic://:50511", publicRelayPool}}
	got, err := bridgeListeners(main)
	if err != nil || !slices.Equal(got, []string{"tcp://:0", "quic://:0", publicRelayPool}) {
		t.Fatal("native listeners not preserved")
	}
	main.ListenAddresses = []string{"tcp://127.0.0.1:1234", publicRelayPool}
	main.RelaysEnabled = false
	got, err = bridgeListeners(main)
	if err != nil || !slices.Equal(got, []string{"tcp://127.0.0.1:0"}) {
		t.Fatal("broadened limited listeners")
	}
	main.GlobalAnnounceServers = []string{"https://example.org/?token=secret"}
	if _, err := bridgeListeners(main); !errors.Is(err, errNetworkUnknown) {
		t.Fatal("copied discovery credentials")
	}
	main.GlobalAnnounceEnabled = false
	main.ListenAddresses = []string{"relay://127.0.0.1:1234/?token=secret"}
	main.RelaysEnabled = true
	if _, err := bridgeListeners(main); !errors.Is(err, errNetworkUnknown) {
		t.Fatal("copied relay credentials")
	}
}
