package syncthing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTrayPauseOnlyResumesOwnedSpaces(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	base := t.TempDir()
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
	for range 2 {
		if err := manager.SetTrayPaused(ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	set(override, false)
	set(override, true)
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, manager)
	tray, err := manager.TrayState(ctx)
	if err != nil || !tray.PausedByTray || len(tray.Spaces) != 3 {
		t.Fatalf("tray state after restart: %+v, error: %v", tray, err)
	}
	for _, space := range tray.Spaces {
		if !space.Paused {
			t.Fatalf("space %s was not paused", space.Label)
		}
	}
	for range 2 {
		if err := manager.SetTrayPaused(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	tray, err = manager.TrayState(ctx)
	if err != nil || tray.PausedByTray || len(tray.Spaces) != 3 {
		t.Fatalf("tray state after resume: %+v, error: %v", tray, err)
	}
	for _, space := range tray.Spaces {
		if space.Paused != (space.ID != active) || space.Path != filepath.Join(base, space.Label) {
			t.Fatalf("resume changed the wrong configuration: %+v", space)
		}
	}
}
