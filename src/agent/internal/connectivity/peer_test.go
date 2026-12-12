package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

type peerActionFixture struct {
	*syncthing.Manager
	fail bool
}

func (e peerActionFixture) Action(context.Context, syncthing.Request) (any, error) {
	if e.fail {
		return nil, errors.New("simulated engine failure")
	}
	return syncthing.Snapshot{}, nil
}

func TestPeerActionsRespectBindingsWithoutActiveTailnet(t *testing.T) {
	ctx := t.Context()
	engine := peerActionFixture{Manager: &syncthing.Manager{}}
	raw := strings.Repeat("a", 56)
	id, err := engine.DeviceID(raw)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	dir := filepath.Join(state, "tailnet")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "bindings.json")
	data := `{"` + id + `":{"scope":{"self":"local","tailnet":"test"},"node":"peer","route":{"native":["dynamic"],"endpoint":"127.0.0.1:22033","resume":true}}}`
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	network := tailnet.New(state)
	if _, err := NativeAddressDevice(engine.Manager, network, raw); !errors.Is(err, ErrAddressRoute) {
		t.Fatal("an offline bridge address could be edited")
	}
	pause := syncthing.Request{Action: "set_device_paused", DeviceID: raw, Paused: new(true)}
	if _, err := PeerAction(ctx, engine, network, pause); err != nil {
		t.Fatal(err)
	}
	var stored map[string]struct{ Route struct{ Resume bool } }
	body, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(body, &stored) != nil || len(stored) != 1 || stored[id].Route.Resume {
		t.Fatal("automatic route recovery could undo an explicit pause")
	}
	remove := syncthing.Request{Action: "remove_device", DeviceID: raw}
	engine.fail = true
	if _, err := PeerAction(ctx, engine, network, remove); err == nil || network.SelectedRoute(id) != "tailnet" {
		t.Fatal("failed engine removal lost the device binding")
	}
	engine.fail = false
	// A directory in place of the bindings file makes atomic writes fail on
	// both Windows and Linux, including when the test runs as root.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := PeerAction(ctx, engine, network, remove); err == nil || !strings.Contains(err.Error(), "未清理") {
		t.Fatal("failed binding cleanup was reported as successful")
	}
	if _, err := NativeAddressDevice(engine.Manager, tailnet.New(state), raw); err == nil {
		t.Fatal("unreadable routing state allowed an address edit")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := PeerAction(ctx, engine, network, remove); err != nil {
		t.Fatal(err)
	}
	if got, err := NativeAddressDevice(engine.Manager, tailnet.New(state), raw); err != nil || got != id {
		t.Fatal("the clean retry did not restore native address editing")
	}
}
