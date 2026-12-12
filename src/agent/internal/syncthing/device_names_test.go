package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDeviceNamesMigrationResumesBeforeAcceptingReports(t *testing.T) {
	local := strings.TrimSuffix(strings.Repeat("AAAAAAA-", 8), "-")
	remote := strings.TrimSuffix(strings.Repeat("BBBBBBB-", 8), "-")
	var deviceWrites, optionWrites, reads atomic.Int32
	var interrupted atomic.Bool
	interrupted.Store(true)
	peerName := atomic.Value{}
	peerName.Store("备注")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /rest/system/status":
			fmt.Fprintf(w, `{"myID":%q}`, local)
		case "GET /rest/config/devices":
			reads.Add(1)
			_ = json.NewEncoder(w).Encode([]deviceConfig{{ID: local, Name: "本机"}, {ID: remote, Name: peerName.Load().(string)}})
		case "PATCH /rest/config/devices/" + remote:
			deviceWrites.Add(1)
			if interrupted.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			var patch map[string]string
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 {
				t.Error("invalid reported name patch")
			}
			peerName.Store(patch["name"])
		case "PATCH /rest/config/options":
			optionWrites.Add(1)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	m := &Manager{root: t.TempDir(), device: local, cmd: &exec.Cmd{}, done: make(chan struct{}), verified: true,
		engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	ctx := t.Context()
	if err := m.prepareDeviceNames(ctx, false); err == nil || optionWrites.Load() != 0 {
		t.Fatal("overwriting was enabled before legacy names were safely migrated")
	}
	m.names = deviceNames{}
	peerName.Store("") // The interrupted write may already have reached the engine.
	interrupted.Store(false)
	if err := m.prepareDeviceNames(ctx, false); err != nil || optionWrites.Load() != 1 {
		t.Fatalf("migration did not resume: %v", err)
	}
	m.networkPrepared = true
	reads.Store(0)
	name, peers, err := m.IdentityProfile(ctx)
	if err != nil || name != "本机" || len(peers) != 1 || peers[0].Alias != "备注" || peers[0].ReportedName != "" || reads.Load() != 1 {
		t.Fatalf("wrong post-migration profile: %q, %+v, %v", name, peers, err)
	}
	for _, invalid := range []string{"", " ", "换\n行", "tail\t", strings.Repeat("名", 81), "\xff"} {
		if m.ApplyReportedName(ctx, remote, invalid) == nil {
			t.Fatal("accepted invalid name")
		}
	}
	other := strings.TrimSuffix(strings.Repeat("CCCCCCC-", 8), "-")
	if m.ApplyReportedName(ctx, local, "wrong") == nil || !errors.Is(m.ApplyReportedName(ctx, other, "wrong"), errDeviceAbsent) {
		t.Fatal("accepted name for self or unpaired identity")
	}
	deviceWrites.Store(0)
	for _, value := range []string{"上报名", "上报名", "备注", "新名"} {
		if err := m.ApplyReportedName(ctx, remote, value); err != nil {
			t.Fatal(err)
		}
	}
	peers, err = m.PairedDevices(ctx)
	if err != nil || len(peers) != 1 || peers[0].Name != "备注" || peers[0].ReportedName != "新名" || deviceWrites.Load() != 3 {
		t.Fatalf("lost alias or rewrote a repeated report: %+v, %v", peers, err)
	}
}

func TestDeviceNamesOnManagedEngines(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION for loopback verification")
	}
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	ctx := context.Background()
	restart := func(m *Manager) Snapshot {
		t.Helper()
		if err := m.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return waitReady(t, m)
	}
	node := func() *Manager {
		t.Helper()
		m, err := New(binary, t.TempDir(), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		m.nativeSync = false
		t.Cleanup(m.Close)
		restart(m)
		return m
	}
	act := func(m *Manager, action, id, label string) Snapshot {
		t.Helper()
		result, err := m.Action(ctx, Request{Action: action, DeviceID: id, Label: label})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return result.(Snapshot)
	}
	a, b := node(), node()
	legacy := func(m, peer *Manager, own, old string) {
		t.Helper()
		act(m, "rename_device", m.device, own)
		act(m, "add_device", peer.device, "")
		if err := m.rest(ctx, "PATCH", "config/options", map[string]bool{"overwriteRemoteDeviceNamesOnConnect": false}, nil); err != nil {
			t.Fatal(err)
		}
		if err := m.rest(ctx, "PATCH", "config/devices/"+peer.device, map[string]string{"name": old}, nil); err != nil {
			t.Fatal(err)
		}
		s := restart(m)
		if len(s.Devices) != 1 || s.Devices[0].Alias != old || s.Devices[0].ReportedName != "" || s.Error != "" {
			t.Fatalf("legacy alias lost or exposed as a report: %+v, %s", s.Devices, s.Error)
		}
	}
	legacy(a, b, "甲", "乙")
	legacy(b, a, "乙", "本地备注")
	connect := func(m, peer *Manager) {
		t.Helper()
		var endpoint string
		waitForPeer(t, "loopback listener", func() bool {
			var err error
			endpoint, _, err = peer.BridgeTargets(ctx)
			return err == nil
		})
		if err := m.WritePeerRouting(ctx, peer.device, []string{"tcp://" + endpoint}, new(false)); err != nil {
			t.Fatal(err)
		}
	}
	connect(a, b)
	connect(b, a)
	expect := func(m *Manager, name, alias, report string) {
		t.Helper()
		waitForPeer(t, "native report "+report, func() bool {
			s := m.Snapshot(ctx)
			return len(s.Devices) == 1 && s.Devices[0].Name == name && s.Devices[0].Alias == alias &&
				s.Devices[0].ReportedName == report && s.Devices[0].Connected != nil && *s.Devices[0].Connected
		})
	}
	expect(a, "乙", "", "乙")
	expect(b, "本地备注", "本地备注", "甲")
	act(b, "rename_device", b.device, "乙二")
	if err := a.WritePeerRouting(ctx, b.device, nil, new(true)); err != nil {
		t.Fatal(err)
	}
	if err := a.ApplyReportedName(ctx, b.device, "拒绝"); err == nil {
		t.Fatal("paused device accepted a report")
	}
	restart(a)
	connect(a, b)
	expect(a, "乙二", "", "乙二")
	act(a, "rename_device", b.device, "乙二") // Preserve an explicit alias equal to the report.
	if err := a.ApplyReportedName(ctx, b.device, "乙三"); err != nil {
		t.Fatal(err)
	}
	expect(a, "乙二", "乙二", "乙三")
	if cfg, err := a.deviceConfig(ctx, b.device); err != nil || cfg.Name != "乙三" {
		t.Fatal("local alias was sent to the engine")
	}
	act(a, "rename_device", b.device, "")
	expect(a, "乙三", "", "乙三")
	act(a, "rename_device", b.device, "只保存在甲")
	act(a, "remove_device", b.device, "")
	if s := act(a, "add_device", b.device, ""); len(s.Devices) != 1 || s.Devices[0].Alias != "" {
		t.Fatal("re-pairing inherited an old alias")
	}
	if err := os.WriteFile(a.namesPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if s := restart(a); s.Error == "" || s.State != "ready" {
		t.Fatal("damaged aliases must surface a warning without blocking synchronization")
	}
	if s := act(a, "remove_device", b.device, ""); len(s.Devices) != 0 {
		t.Fatal("damaged aliases prevented removal")
	}
	if raw, err := os.ReadFile(a.namesPath()); err != nil || string(raw) != "{" {
		t.Fatal("overwrote an unreadable alias store")
	}
}
