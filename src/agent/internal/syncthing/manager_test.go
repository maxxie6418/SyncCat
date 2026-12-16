package syncthing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAllowedDirectory(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	files := filepath.Join(base, "files")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(files, 0700); err != nil {
		t.Fatal(err)
	}
	m, err := New(filepath.Join(base, "unused-engine"), data, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	for _, bad := range []string{"relative", base, data, filepath.Join(base, "missing")} {
		if _, err := m.allowedDir(bad); err == nil {
			t.Fatalf("unexpectedly accepted %s", bad)
		}
	}
	if _, err := m.allowedDir(files); err != nil {
		t.Fatal(err)
	}
}

func waitReady(t *testing.T, m *Manager) Snapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s := m.Snapshot(context.Background())
		if s.State == "ready" {
			return s
		}
		if s.State == "unavailable" {
			t.Fatalf("engine unavailable: %s", s.Error)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("engine readiness timed out")
	return Snapshot{}
}

// Windows TEMP may use an 8.3 alias. Use the same resolved directory as
// allowedDir for engine fixtures and exact path comparisons.
func engineTempDir(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func TestManagedEngine(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	version := os.Getenv("SYNCCAT_TEST_ENGINE_VERSION")
	base := engineTempDir(t)
	root := filepath.Join(base, "app")
	directory := filepath.Join(base, "space")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(directory, "user.txt")
	if err := os.WriteFile(sample, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := New(binary, root, "test", version)
	if err != nil {
		t.Fatal(err)
	}
	// This regression still exercises the local-only M0 configuration.
	m.nativeSync = false
	defer m.Close()
	if second, err := New(binary, root, "test", version); err == nil {
		second.Close()
		t.Fatal("duplicate owner accepted")
	}
	ctx := context.Background()
	if err = m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s := waitReady(t, m)
	if s.OnlineDeviceCount == nil || *s.OnlineDeviceCount != 1 || s.Traffic == nil || s.EngineMemoryBytes == nil {
		t.Fatal("real single-node connection totals or memory metrics missing")
	}
	if len(s.Spaces) != 0 || s.EngineVersion != version || s.Device == "" {
		t.Fatalf("unexpected first-run snapshot: %#v", s)
	}
	// A different TLS listener winning the port race must never see the API header.
	var foreignRequests atomic.Int32
	foreign := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { foreignRequests.Add(1) }))
	defer foreign.Close()
	original := m.address
	m.address = strings.TrimPrefix(foreign.URL, "https://")
	state, _ := m.status(ctx)
	m.address = original
	if state == "ready" || foreignRequests.Load() != 0 {
		t.Fatal("foreign listener was trusted")
	}
	// Verify the effective listener and discovery settings after the engine has loaded them.
	var opts struct {
		GlobalAnnounceEnabled, LocalAnnounceEnabled, NATEnabled, RelaysEnabled bool
		ListenAddresses                                                        []string
	}
	if err = m.rest(ctx, "GET", "config/options", nil, &opts); err != nil {
		t.Fatal(err)
	}
	if opts.GlobalAnnounceEnabled || opts.LocalAnnounceEnabled || opts.RelaysEnabled || opts.NATEnabled || len(opts.ListenAddresses) != 1 || opts.ListenAddresses[0] != "tcp://127.0.0.1:0" {
		t.Fatalf("unexpected single-node settings: %+v", opts)
	}
	add := Request{Action: "add_space", Path: directory}
	first, err := m.Action(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	created := first.(AddSpaceResult)
	if !created.Created || created.SpaceID == "" || len(created.Spaces) != 1 || created.Spaces[0].ID != created.SpaceID {
		t.Fatal("new space response did not identify the created space")
	}
	second, err := m.Action(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	reused := second.(AddSpaceResult)
	if reused.Created || reused.SpaceID != created.SpaceID || len(reused.Spaces) != 1 || reused.Spaces[0].Label != "space" {
		t.Fatal("duplicate selection did not identify the existing space")
	}
	id := reused.SpaceID
	nested := filepath.Join(directory, "nested")
	if err = os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Action(ctx, Request{Action: "add_space", Path: nested}); err == nil {
		t.Fatal("overlapping space accepted")
	}
	yes, no := true, false
	if _, err = m.Action(ctx, Request{Action: "set_paused", ID: id, Paused: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Action(ctx, Request{Action: "scan", ID: id}); err == nil {
		t.Fatal("paused scan accepted")
	}
	identity := s.Device
	for _, label := range []string{"", "名称\n另一行"} {
		if _, err = m.Action(ctx, Request{Action: "rename_space", ID: id, Label: label}); err == nil {
			t.Fatal("invalid label accepted")
		}
	}
	for i := 0; i < 2; i++ {
		result, err := m.Action(ctx, Request{Action: "rename_space", ID: id, Label: " 我的资料 "})
		if err != nil {
			t.Fatal(err)
		}
		f := result.(Snapshot).Spaces[0]
		if f.Label != "我的资料" || f.ID != id || f.Path != directory || f.LocalFiles != nil || f.LocalBytes != nil {
			t.Fatal("rename changed configuration or returned unobserved counts")
		}
	}
	if err = m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s = waitReady(t, m)
	if s.Device != identity || len(s.Spaces) != 1 || !s.Spaces[0].Paused || s.Spaces[0].Label != "我的资料" {
		t.Fatal("restart did not preserve identity and space")
	}
	moved := filepath.Join(base, "moved")
	if err = os.Rename(directory, moved); err != nil {
		t.Fatal(err)
	}
	f := m.Snapshot(ctx).Spaces[0]
	if f.Issue == "" || f.State != "paused" || f.LocalFiles != nil || f.LocalBytes != nil {
		t.Fatal("missing paused directory not distinguished")
	}
	if err = os.Rename(moved, directory); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Action(ctx, Request{Action: "set_paused", ID: id, Paused: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Action(ctx, Request{Action: "scan", ID: id}); err != nil {
		t.Fatal(err)
	}
	p, err := m.Action(ctx, Request{Action: "space_path", ID: id})
	if err != nil || p != directory {
		t.Fatal("configured folder lookup failed")
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		f = m.Snapshot(ctx).Spaces[0]
		if f.LocalFiles != nil && *f.LocalFiles == 1 && f.LocalBytes != nil && *f.LocalBytes == int64(len("original")) && f.Issue == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing real index counts: %+v", f)
		}
		time.Sleep(100 * time.Millisecond)
	}
	for i := 0; i < 2; i++ {
		result, err := m.Action(ctx, Request{Action: "remove_space", ID: id})
		if err != nil || len(result.(Snapshot).Spaces) != 0 {
			t.Fatal("configuration removal or retry failed", err)
		}
	}
	if err = m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if len(waitReady(t, m).Spaces) != 0 {
		t.Fatal("removed folder reappeared after engine restart")
	}
	m.stop()
	contents, err := os.ReadFile(sample)
	if err != nil || string(contents) != "original" {
		t.Fatal("user file lost")
	}
}
