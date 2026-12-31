package syncthing

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSharingMemberRequiresPlainActiveSpace(t *testing.T) {
	var space Space
	if err := json.Unmarshal([]byte(`{"id":"A","type":"receiveonly","markerName":".syncCat","devices":[{"deviceID":"desktop"},{"deviceID":"archive","encryptionPassword":"not-empty"},{"deviceID":"opaque","encrypted":true}]}`), &space); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"", "other", "archive", "opaque"} {
		if plainSharingMember(space, device) {
			t.Errorf("unexpected eligible member %s", device)
		}
	}
	for _, mode := range []string{modeReceive, modeSend, modeTwoWay} {
		space.Mode = mode
		if !plainSharingMember(space, "desktop") {
			t.Errorf("blocked trusted peer in %s", mode)
		}
	}
	space.Paused = true
	if plainSharingMember(space, "desktop") {
		t.Fatal("paused space shared")
	}
	space.Paused = false
	space.Mode = "receiveencrypted"
	if plainSharingMember(space, "desktop") {
		t.Fatal("encrypted-only replica shared")
	}
	space.Mode = modeTwoWay
	space.MarkerName = pendingMarker
	if plainSharingMember(space, "desktop") {
		t.Fatal("unconfirmed folder shared")
	}
}

func TestSharingDirectoryEvidence(t *testing.T) {
	original := indexedFile{Type: "FILE_INFO_TYPE_DIRECTORY", Version: []string{"B:3", "A:2"}}
	version := indexedDirectoryVersion(original)
	if len(version) != 64 || !slices.Equal(original.Version, []string{"B:3", "A:2"}) {
		t.Fatal("invalid evidence or modified engine data")
	}
	other := original
	other.Version = []string{"A:2", "B:3"}
	if indexedDirectoryVersion(other) != version {
		t.Fatal("counter order affected identity")
	}
	other.Version = []string{"A:2", "B:4"}
	if indexedDirectoryVersion(other) == version {
		t.Fatal("counter change ignored")
	}
	for _, mutate := range []func(*indexedFile){
		func(v *indexedFile) { v.Type = "FILE_INFO_TYPE_FILE" },
		func(v *indexedFile) { v.Type = "FILE_INFO_TYPE_SYMLINK" },
		func(v *indexedFile) { v.Ignored = true },
		func(v *indexedFile) { v.Invalid = true },
		func(v *indexedFile) { v.Deleted = true },
		func(v *indexedFile) { v.MustRescan = true },
		func(v *indexedFile) { v.Version = nil },
	} {
		bad := original
		mutate(&bad)
		if indexedDirectoryVersion(bad) != "" {
			t.Fatal("unsafe folder supplied arrival evidence")
		}
	}
}

func TestSharingLANOnlyUsesDirectPrivateEndpoint(t *testing.T) {
	m := &Manager{}
	p := peerConnection{Connected: true, connectionInfo: connectionInfo{Address: "192.168.1.71:22001", Type: "tcp-client"}}
	if got := m.sharingEndpoint("server", p); got.String() != "192.168.1.71" {
		t.Fatal(got)
	}
	for _, address := range []string{"127.0.0.1:22001", "100.64.1.2:22001", "8.8.8.8:22001", "[::1]:22001", "nas.local:22001", "192.168.1.71"} {
		candidate := p
		candidate.Address = address
		if m.sharingEndpoint("server", candidate).IsValid() {
			t.Errorf("unsafe endpoint %s", address)
		}
	}
	p.Type = "relay-client"
	if m.sharingEndpoint("server", p).IsValid() {
		t.Fatal("dialed a relay")
	}
	p.Type = "quic-server"
	p.Paused = true
	if m.sharingEndpoint("server", p).IsValid() {
		t.Fatal("dialed a paused device")
	}
	p.Paused = false
	p.Connected = false
	if m.sharingEndpoint("server", p).IsValid() {
		t.Fatal("dialed a stale address")
	}
}
