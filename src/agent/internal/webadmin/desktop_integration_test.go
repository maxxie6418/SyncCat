//go:build synccat_integration

package webadmin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	st "synccat/agent/internal/syncthing"
)

// Exercise the desktop IPC payloads on actual indexed files, including
// asynchronous polling, Syncthing's own versions and offline conflicts.
func TestDesktopRecoveryPeers(t *testing.T) {
	st.OptInSync(t)
	ctx := t.Context()
	a, b := st.NewLoopbackPeer(t, false), st.NewLoopbackPeer(t, false)
	st.PairLoopback(t, a, b)
	id := a.Do(t, st.Request{Action: "add_space", Path: a.Files}).(st.AddSpaceResult).SpaceID
	dst := st.OfferLoopback(t, a, b, id)
	b.Do(t, st.Request{Action: "accept_space", ID: id, DeviceID: a.ID, Path: dst})
	b.Do(t, st.Request{Action: "space_version_settings", ID: id, VersionSettings: &st.VersionSettings{Count: 5}})
	c := Console{Manager: b.Manager, State: b.State, Gate: make(chan struct{}, 1)}
	var err error
	c.Activity, err = OpenDesktopActivity(c.State)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Activity.Close()
	defer c.CloseRecovery()
	wait := func(what string, ok func() bool) {
		t.Helper()
		st.AwaitLoopback(t, what, 45*time.Second, 100*time.Millisecond, ok)
	}
	run := func(req LocalRecoveryRequest, out any) {
		t.Helper()
		req.Space = id
		action := req.Action
		wait("desktop "+action, func() bool {
			c.Gate <- struct{}{}
			result, err := c.LocalRecovery(ctx, req)
			<-c.Gate
			if err != nil {
				t.Fatalf("%s failed: %v", action, err)
			}
			if pending, ok := result.(map[string]string); ok && pending["pending"] != "" {
				req = LocalRecoveryRequest{Action: "poll", Tag: pending["pending"]}
				return false
			}
			if out != nil {
				raw, err := json.Marshal(result)
				if err != nil || json.Unmarshal(raw, out) != nil {
					t.Fatal(action, "invalid response")
				}
			}
			return true
		})
	}
	name := "sample.txt"
	read := func(dir, file string) string { buf, _ := os.ReadFile(filepath.Join(dir, file)); return string(buf) }
	write := func(p st.LoopbackPeer, dir, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		p.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	}
	for _, value := range []string{"first version", "second revision on sender"} {
		write(a, a.Files, value)
		wait("download revision", func() bool { return read(dst, name) == value })
	}
	var list struct{ Versions []versionEntry }
	run(LocalRecoveryRequest{Action: "versions"}, &list)
	var engineID string
	for _, v := range list.Versions {
		if v.Path == name && strings.HasPrefix(v.ID, "engine-") {
			engineID = v.ID
		}
	}
	if engineID == "" {
		t.Fatal("missing real engine version")
	}
	var review recoveryReview
	run(LocalRecoveryRequest{Action: "review", ID: engineID}, &review)
	var preview struct{ Text string }
	run(LocalRecoveryRequest{Action: "preview", ID: engineID, Revision: review.Source}, &preview)
	if preview.Text != "first version" {
		t.Fatal("unexpected version")
	}
	run(LocalRecoveryRequest{Action: "restore", ID: engineID, Review: review}, nil)
	b.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	wait("restored version synced", func() bool { return read(a.Files, name) == "first version" })
	t.Log("engine restore and return transfer passed")
	pause := func(paused bool) { a.Do(t, st.Request{Action: "set_device_paused", DeviceID: b.ID, Paused: &paused}) }
	pause(true)
	wait("both disconnected", func() bool { return !a.Connection(t, b.ID).Connected && !b.Connection(t, a.ID).Connected })
	write(a, a.Files, "source after offline edit")
	write(b, dst, "receiver independently modified the note")
	pause(false)
	var conflict string
	wait("retained conflict", func() bool {
		entries, err := os.ReadDir(dst)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "sample.sync-conflict-") && read(dst, e.Name()) != "" && read(dst, e.Name()) == read(a.Files, e.Name()) {
				conflict = e.Name()
				return read(dst, name) == read(a.Files, name)
			}
		}
		return false
	})
	var files struct{ Conflicts []conflictEntry }
	run(LocalRecoveryRequest{Action: "conflicts"}, &files)
	if len(files.Conflicts) != 1 || files.Conflicts[0].Path != conflict {
		t.Fatal("real conflict missing")
	}
	old := read(dst, name)
	want := read(dst, conflict)
	if old == want || want == "" {
		t.Fatal("conflict contents")
	}
	run(LocalRecoveryRequest{Action: "review", Path: conflict}, &review)
	var resolved struct{ Archives []versionEntry }
	run(LocalRecoveryRequest{Action: "resolve", Path: conflict, Review: review, Keep: "conflict"}, &resolved)
	if len(resolved.Archives) == 0 {
		t.Fatal("missing backup")
	}
	b.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	wait("resolved version synced", func() bool {
		_, e := os.Stat(filepath.Join(a.Files, conflict))
		return os.IsNotExist(e) && read(a.Files, name) == want && read(dst, name) == want
	})
	var archived bool
	for _, v := range resolved.Archives {
		run(LocalRecoveryRequest{Action: "review", ID: v.ID}, &review)
		run(LocalRecoveryRequest{Action: "preview", ID: v.ID, Revision: review.Source}, &preview)
		if preview.Text == old {
			archived = true
		}
	}
	if !archived {
		t.Fatal("previous original was not preserved")
	}
	t.Log("conflict resolution, original archive and return transfer passed")
}
