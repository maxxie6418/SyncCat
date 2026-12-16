package syncthing

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTrayFilesSeparateActiveFromWaiting(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/db/need" || r.URL.Query().Get("folder") != "local+space" || r.URL.Query().Get("perpage") != "12" {
			t.Errorf("unexpected tray queue request: %s", r.URL)
		}
		fmt.Fprint(w, `{"progress":[{"name":"active.bin"}],"queued":[{"name":"active.bin"},{"name":"next.txt"}],"rest":[{"name":"../outside.txt"},{"name":"later.txt"}]}`)
	}))
	defer server.Close()
	manager := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	want := []TrayTask{
		{Space: "local+space", Path: "active.bin", State: "syncing"},
		{Space: "local+space", Path: "next.txt", State: "sync-waiting"},
		{Space: "local+space", Path: "later.txt", State: "sync-waiting"},
	}
	if got := manager.trayFiles(context.Background(), "local+space"); !slices.Equal(got, want) {
		t.Fatalf("tray queue = %+v, want %+v", got, want)
	}
}

func TestTransferPauseOnlyResumesOwnedSpaces(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	// Windows can return an 8.3 alias for TEMP. Match the resolved paths
	// stored by allowedDir while still checking the exact path after resume.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager, err := New(binary, filepath.Join(base, "app"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.nativeSync = false
	ctx := context.Background()
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, manager)
	add := func(name string) string {
		t.Helper()
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		result, err := manager.Action(ctx, Request{Action: "add_space", Path: dir})
		if err != nil {
			t.Fatal(err)
		}
		return result.(AddSpaceResult).SpaceID
	}
	active, manual, override := add("active"), add("manual"), add("override")
	set := func(id string, paused bool) {
		t.Helper()
		if _, err := manager.Action(ctx, Request{Action: "set_paused", ID: id, Paused: &paused}); err != nil {
			t.Fatal(err)
		}
	}
	set(manual, true)
	bulk := func(paused bool) {
		t.Helper()
		result, err := manager.Action(ctx, Request{Action: "set_transfer_paused", Paused: &paused})
		if err != nil {
			t.Fatal(err)
		}
		if result.(Snapshot).TransferPaused != paused {
			t.Fatalf("snapshot did not reflect transfer pause %t", paused)
		}
	}
	for range 2 {
		bulk(true)
	}
	set(override, false)
	set(override, true)
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, manager)
	tray, err := manager.TrayState(ctx)
	if err != nil || !tray.TransferPaused || len(tray.Spaces) != 3 {
		t.Fatalf("tray state after restart: %+v, error: %v", tray, err)
	}
	for _, space := range tray.Spaces {
		if !space.Paused {
			t.Fatalf("space %s was not paused", space.Label)
		}
	}
	for range 2 {
		bulk(false)
	}
	tray, err = manager.TrayState(ctx)
	if err != nil || tray.TransferPaused || len(tray.Spaces) != 3 {
		t.Fatalf("tray state after resume: %+v, error: %v", tray, err)
	}
	for _, space := range tray.Spaces {
		if space.Paused != (space.ID != active) || space.Path != filepath.Join(base, space.Label) {
			t.Fatalf("resume changed the wrong configuration: %+v", space)
		}
	}
}
