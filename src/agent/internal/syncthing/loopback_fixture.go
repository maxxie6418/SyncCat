//go:build synccat_integration

package syncthing

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// LoopbackPeer keeps the external integration suite off the real discovery,
// relay and NAT services. The production API never exposes the engine REST API.
type LoopbackPeer struct {
	*Manager
	ID, Address, Files, State string
	Command                   *exec.Cmd
}

func NewLoopbackPeer(t *testing.T, service bool) LoopbackPeer {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, files := filepath.Join(root, "state"), filepath.Join(root, "files")
	if err := os.Mkdir(files, 0700); err != nil {
		t.Fatal(err)
	}
	binary, version := os.Getenv("SYNCCAT_TEST_ENGINE"), os.Getenv("SYNCCAT_TEST_ENGINE_VERSION")
	var m *Manager
	if service {
		m, err = NewService(binary, state, files, "test", version, 22001)
	} else {
		m, err = New(binary, state, "test", version)
	}
	if err != nil {
		t.Fatal(err)
	}
	m.nativeSync = false
	t.Cleanup(m.Close)
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitLoopbackReady(t, m)
	addr, err := freeAddress()
	if err != nil {
		t.Fatal(err)
	}
	p := LoopbackPeer{m, m.device, "tcp://" + addr, files, state, m.cmd}
	p.Rest(t, "PATCH", "config/options", map[string]any{"listenAddresses": []string{p.Address}, "reconnectionIntervalS": 2}, nil)
	return p
}

func (p LoopbackPeer) Rest(t *testing.T, method, path string, in, out any) {
	t.Helper()
	if err := p.rest(t.Context(), method, path, in, out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

func (p LoopbackPeer) Do(t *testing.T, req Request) any {
	t.Helper()
	result, err := p.Action(t.Context(), req)
	if err != nil {
		t.Fatalf("%s: %v", req.Action, err)
	}
	return result
}

func (p LoopbackPeer) Pair(t *testing.T, other LoopbackPeer) {
	t.Helper()
	p.Do(t, Request{Action: "add_device", DeviceID: other.ID})
	p.Rest(t, "PATCH", "config/devices/"+url.PathEscape(other.ID), map[string][]string{"addresses": {other.Address}}, nil)
}

func (p LoopbackPeer) Connection(t *testing.T, id string) peerConnection {
	t.Helper()
	connections, err := p.engineAPI.connections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return connections.Connections[id]
}

func OptInSync(t *testing.T) {
	t.Helper()
	if os.Getenv("SYNCCAT_TEST_SYNC") != "1" || os.Getenv("SYNCCAT_TEST_ENGINE") == "" {
		t.Skip("opt in with SYNCCAT_TEST_SYNC=1 and the pinned SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION")
	}
	for _, name := range []string{"ALL_PROXY", "all_proxy"} {
		t.Setenv(name, "")
	}
}

func AwaitLoopback(t *testing.T, what string, timeout, interval time.Duration, done func() bool) {
	t.Helper()
	until := time.Now().Add(timeout)
	for time.Now().Before(until) {
		if done() {
			return
		}
		time.Sleep(interval)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func PairLoopback(t *testing.T, a, b LoopbackPeer) {
	t.Helper()
	a.Pair(t, b)
	b.Pair(t, a)
	AwaitLoopback(t, "paired loopback engines", 30*time.Second, 100*time.Millisecond, func() bool {
		return a.Connection(t, b.ID).Connected && b.Connection(t, a.ID).Connected
	})
}

func OfferLoopback(t *testing.T, a, b LoopbackPeer, id string) string {
	t.Helper()
	a.Do(t, Request{Action: "share_space", ID: id, DeviceID: b.ID})
	AwaitLoopback(t, "shared folder invitation", 30*time.Second, 150*time.Millisecond, func() bool {
		return slices.ContainsFunc(b.Snapshot(t.Context()).Invitations, func(offer Invitation) bool {
			return offer.FolderID == id && offer.DeviceID == a.ID
		})
	})
	dst := filepath.Join(b.Files, "receive")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	return dst
}

func waitLoopbackReady(t *testing.T, m *Manager) {
	t.Helper()
	AwaitLoopback(t, "loopback engine to start", 20*time.Second, 100*time.Millisecond, func() bool {
		s := m.Snapshot(t.Context())
		if s.State == "unavailable" {
			t.Fatal(s.Error)
		}
		return s.State == "ready"
	})
}

func (p *LoopbackPeer) Restart(t *testing.T) {
	t.Helper()
	if err := p.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitLoopbackReady(t, p.Manager)
	if p.device != p.ID {
		t.Fatal("restart changed device ID")
	}
	p.Command = p.cmd
}
