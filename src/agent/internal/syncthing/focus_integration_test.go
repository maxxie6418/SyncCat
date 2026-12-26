//go:build synccat_integration

package syncthing_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	st "synccat/agent/internal/syncthing"
)

// Check the engine's real db/scan subpath semantics and db/file evidence.
// An unwatched sibling is a control for an unintended full-space scan.
func TestFocusedScanAndFileEvidence(t *testing.T) {
	st.OptInSync(t)
	a, b := st.NewLoopbackPeer(t, false), st.NewLoopbackPeer(t, true)
	st.PairLoopback(t, a, b)
	ctx := t.Context()
	const sub, file = "team & shared/notes", "sample #1.txt"
	dir := filepath.Join(a.Files, sub)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := a.Do(t, st.Request{Action: "add_space", Path: a.Files}).(st.AddSpaceResult).SpaceID
	dest := st.OfferLoopback(t, a, b, id)
	b.Do(t, st.Request{Action: "accept_space", ID: id, DeviceID: a.ID, Path: dest})
	a.Do(t, st.Request{Action: "set_scan_options", ID: id, Watcher: new(false), ScanEvery: new(0)})
	focus := func(kind string) {
		t.Helper()
		a.Do(t, st.Request{Action: "native", Native: &st.NativeRequest{Kind: kind, Space: id, Path: sub}})
	}
	focus("focus_add")
	a.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	local := filepath.Join(dir, file)
	for _, name := range []string{local, filepath.Join(filepath.Dir(dir), "outside.txt")} {
		if err := os.WriteFile(name, []byte("scoped"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	focus("focus_scan")
	st.AwaitLoopback(t, "receive focused file", 30*time.Second, 100*time.Millisecond, func() bool {
		data, err := os.ReadFile(filepath.Join(dest, sub, file))
		return err == nil && string(data) == "scoped"
	})
	availability := func() st.FileAvailability {
		t.Helper()
		info, err := os.Stat(local)
		if err != nil {
			t.Fatal(err)
		}
		return a.FileAvailability(ctx, id, sub+"/"+file, info)
	}
	st.AwaitLoopback(t, "remote has complete current version", 15*time.Second, 100*time.Millisecond, func() bool {
		got := availability()
		return got.State == "matched" && got.Devices[b.ID] == "available"
	})
	s := a.Snapshot(ctx)
	if len(s.Spaces) != 1 || s.Spaces[0].LocalFiles == nil || *s.Spaces[0].LocalFiles != 1 {
		t.Fatal("focused scan indexed files outside the selected directory")
	}
	if err := os.WriteFile(local, []byte("unindexed local edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := availability(); got.State != "scanning" || len(got.Devices) != 0 {
		t.Fatal("previous receipt exposed as evidence for an unindexed edit")
	}
	focus("focus_remove")
	if _, err := a.Native(ctx, &st.NativeRequest{Kind: "focus_scan", Space: id, Path: sub}); err == nil {
		t.Fatal("started focused scan after removal")
	}
	// Syncthing expands an unknown parent to its nearest indexed ancestor.
	// With the watcher disabled, none of these new paths are in the index.
	const nested = "new/selected"
	if err := os.MkdirAll(filepath.Join(a.Files, nested), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Files, "new", "sibling.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	a.Do(t, st.Request{Action: "native", Native: &st.NativeRequest{Kind: "focus_add", Space: id, Path: nested}})
	if _, err := a.Native(ctx, &st.NativeRequest{Kind: "focus_scan", Space: id, Path: nested}); err == nil {
		t.Fatal("started a scan that would include an unselected sibling")
	}
	if _, err := a.Action(ctx, st.Request{Action: "scan_path", ID: id, Sub: nested}); err == nil {
		t.Fatal("ordinary partial scan accepted an unindexed parent")
	}
}
