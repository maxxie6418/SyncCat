package tailnet

import (
	"testing"

	"tailscale.com/ipn/ipnstate"
)

func TestPeerPathUsesActiveEndpointInsteadOfHomeRelay(t *testing.T) {
	peer := &ipnstate.PeerStatus{CurAddr: "192.0.2.7:41641", Relay: "test"}
	if got := peerPath(peer); got.Transport != "" {
		t.Fatalf("idle peer has an unverified transport: %+v", got)
	}
	peer.Active = true
	if got := peerPath(peer); got.Transport != "direct" || got.Endpoint != peer.CurAddr || got.Region != "" {
		t.Fatalf("direct endpoint did not take priority: %+v", got)
	}
	peer.CurAddr, peer.PeerRelay = "", "192.0.2.8:41641:vni:9"
	if got := peerPath(peer); got.Transport != "peer-relay" || got.Endpoint != "192.0.2.8:41641" {
		t.Fatalf("peer relay endpoint was not recognized: %+v", got)
	}
	peer.PeerRelay = ""
	if got := peerPath(peer); got.Transport != "derp" || got.Endpoint != "" || got.Region != "test" {
		t.Fatalf("DERP region was not kept distinct from an endpoint: %+v", got)
	}
}
