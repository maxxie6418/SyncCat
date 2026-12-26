//go:build synccat_integration

package syncthing

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Interrupt a real pull, then restart the receiver without its source.
// Syncthing reports both conditions in folder/errors even though no local
// file needs repair. Reconnecting the same peer must suffice to finish.
func TestSourceWaitAfterRestart(t *testing.T) {
	OptInSync(t)
	ctx := t.Context()
	source, receiver := NewLoopbackPeer(t, false), NewLoopbackPeer(t, false)
	PairLoopback(t, source, receiver)
	receiver.Rest(t, "PATCH", "config/options", map[string]any{"limitBandwidthInLan": true, "maxRecvKbps": 512}, nil)
	id := source.Do(t, Request{Action: "add_space", Path: source.Files}).(AddSpaceResult).SpaceID
	dest := OfferLoopback(t, source, receiver, id)
	receiver.Do(t, Request{Action: "accept_space", ID: id, DeviceID: source.ID, Path: dest})

	const name = "resume.bin"
	data := make([]byte, 16<<20)
	rand.Read(data)
	if err := os.WriteFile(filepath.Join(source.Files, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	source.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	type status struct {
		State                  string
		Errors, NeedTotalItems int
	}
	read := func() status {
		t.Helper()
		var s status
		receiver.Rest(t, "GET", "db/status?folder="+id, nil, &s)
		return s
	}
	AwaitLoopback(t, "partially received file", 30*time.Second, 100*time.Millisecond, func() bool {
		s := read()
		// File blocks can travel over a secondary connection.
		return s.State == "syncing" && s.NeedTotalItems > 0 && receiver.Connection(t, source.ID).InBytes > 1<<20
	})

	waitForSource := func(step string) {
		t.Helper()
		AwaitLoopback(t, step, 30*time.Second, 150*time.Millisecond, func() bool {
			s := read()
			if s.State != "idle" || s.Errors == 0 || s.NeedTotalItems == 0 || receiver.Connection(t, source.ID).Connected {
				return false
			}
			spaces := receiver.Snapshot(ctx).Spaces
			if len(spaces) != 1 || spaces[0].ID != id || spaces[0].State != "source-waiting" {
				return false
			}
			if spaces[0].Issue != "" || spaces[0].ErrorCount != 0 {
				t.Fatalf("%s: source wait counted as a file error", step)
			}
			if spaces[0].ErrorsPending {
				return false
			}
			queue, err := receiver.ActivityQueue(ctx, nil)
			if err != nil || len(queue.Items) != 1 || queue.Items[0].Path != name ||
				queue.Items[0].State != "source-waiting" || queue.Items[0].Reason != "awaiting-device" {
				return false
			}
			tray, err := receiver.TrayState(ctx)
			return err == nil && len(tray.Queue) == 1 && tray.Queue[0].Path == name && tray.Queue[0].State == "source-waiting"
		})
		page, err := receiver.Native(ctx, &NativeRequest{Kind: "errors", Space: id})
		if err != nil || len(page.(NativePage).Items) != 0 {
			t.Fatalf("%s: expected empty file error list, err=%v", step, err)
		}
	}
	source.stop()
	waitForSource("source disconnected during transfer")
	receiver.Restart(t)
	waitForSource("receiver restarted while source offline")

	receiver.Rest(t, "PATCH", "config/options", map[string]any{"maxRecvKbps": 0}, nil)
	source.Restart(t)
	AwaitLoopback(t, "automatic recovery after reconnect", 60*time.Second, 150*time.Millisecond, func() bool {
		s := read()
		if s.State != "idle" || s.Errors != 0 || s.NeedTotalItems != 0 || !receiver.Connection(t, source.ID).Connected {
			return false
		}
		spaces := receiver.Snapshot(ctx).Spaces
		return len(spaces) == 1 && spaces[0].State == "idle" && spaces[0].Issue == "" && spaces[0].ErrorCount == 0
	})
	if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || !bytes.Equal(got, data) {
		t.Fatal("resumed file did not match the source")
	}
}
