package syncthing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func waitForPeer(t *testing.T, describe string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", describe)
}

func TestNativePeerLifecycle(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	ctx := context.Background()
	root := canonicalTempDir(t)
	newPeer := func(name string) (*Manager, string) {
		t.Helper()
		manager, err := New(binary, filepath.Join(root, name), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		// Keep the integration on loopback, including discovery and relay settings.
		manager.nativeSync = false
		t.Cleanup(manager.Close)
		if err := manager.Start(ctx); err != nil {
			t.Fatal(err)
		}
		waitReady(t, manager)
		addr, err := freeAddress()
		if err != nil {
			t.Fatal(err)
		}
		target := "tcp://" + addr
		if err := manager.rest(ctx, "PATCH", "config/options", map[string][]string{"listenAddresses": {target}}, nil); err != nil {
			t.Fatal(err)
		}
		return manager, target
	}
	a, aAddr := newPeer("agent-a")
	b, bAddr := newPeer("agent-b")
	readActivity := b.CaptureActivity()
	activityGeneration, activityCursor, _, err := readActivity(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	action := func(m *Manager, req Request) any {
		t.Helper()
		result, err := m.Action(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		return result
	}
	blank := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	copyFile := func(dir, name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fileIs := func(dir, name, value string) bool {
		got, err := os.ReadFile(filepath.Join(dir, name))
		return err == nil && string(got) == value
	}
	register := func(m, other *Manager) {
		t.Helper()
		action(m, Request{Action: "add_device", DeviceID: strings.ToLower(strings.ReplaceAll(other.device, "-", "")), Label: "对端"})
	}
	setEndpoint := func(m, other *Manager, addr string) {
		t.Helper()
		if err := m.rest(ctx, "PATCH", "config/devices/"+url.PathEscape(other.device), map[string][]string{"addresses": {addr}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	guardCalls := 0
	a.SetPeerRegistrationGuard(func(id string) error {
		guardCalls++
		if id != b.device || guardCalls != 2 {
			return errors.New("stale binding could not be cleared")
		}
		return nil
	})
	addB := Request{Action: "add_device", DeviceID: b.device}
	if _, err := a.Action(ctx, addB); err == nil || len(a.Snapshot(ctx).Devices) != 0 {
		t.Fatal("failed cleanup allowed a new pairing")
	}
	// Keep discovery off and withhold the endpoint until both peers are registered.
	// A one-sided dial can briefly report connected before the remote rejects it.
	register(a, b)
	action(a, addB)
	if guardCalls != 2 {
		t.Fatal("re-registering an existing peer touched its binding")
	}
	a.SetPeerRegistrationGuard(nil)
	waitForPeer(t, "one-sided registration settles without an authenticated connection", func() bool {
		snapshot := a.Snapshot(ctx)
		return len(snapshot.Devices) == 1 && snapshot.Devices[0].Connected != nil && !*snapshot.Devices[0].Connected
	})
	if err := a.PeerDisconnected(ctx, b.device); err != nil || a.DiscoveredAddresses(ctx, b.device) == nil {
		t.Fatalf("offline peer and discovery cache should be readable: %v", err)
	}
	if _, err := a.observationEvents(ctx, 0); err != nil {
		t.Fatal(err)
	}
	info, err := a.peerInfo(ctx, b.device, nil)
	if err != nil {
		t.Fatal(err)
	}
	compression := info.(map[string]any)["values"].(map[string]string)["compression"]
	for _, v := range []string{"always", "never", compression} {
		if _, e := a.peerInfo(ctx, b.device, &PolicyChange{"compression", compression, v}); e != nil {
			t.Fatalf("compression %s to %s: %v", compression, v, e)
		}
		compression = v
	}
	register(b, a)
	setEndpoint(a, b, bAddr)
	setEndpoint(b, a, aAddr)
	connected := func() bool {
		snapshot := a.Snapshot(ctx)
		return len(snapshot.Devices) == 1 && snapshot.Devices[0].Connected != nil && *snapshot.Devices[0].Connected && snapshot.Devices[0].Path == "tcp"
	}
	waitForPeer(t, "native TCP pairing", connected)
	if a.PeerDisconnected(ctx, b.device) == nil {
		t.Fatal("connected peer allowed retry")
	}
	seen, err := a.observationEvents(ctx, 0)
	if err != nil || len(seen) == 0 || seen[len(seen)-1].Device != b.device || !seen[len(seen)-1].Opened {
		t.Fatalf("missing connection history: %d, %v", len(seen), err)
	}
	hasVersion := func(batch ActivityBatch, id string) bool {
		return slices.ContainsFunc(batch.Connections, func(connection DeviceConnectionEvent) bool {
			return connection.Device == id && connection.EngineVersion == os.Getenv("SYNCCAT_TEST_ENGINE_VERSION") && !connection.At.IsZero()
		})
	}
	_, _, events, err := readActivity(ctx, activityGeneration, activityCursor)
	if err != nil || !hasVersion(events, a.device) {
		t.Fatalf("device-connected event missed the peer version: %v, %v", events.Connections, err)
	}
	senderGen, senderCursor, bootstrap, err := a.CaptureActivity()(ctx, 0, 0)
	if err != nil || !hasVersion(bootstrap, b.device) {
		t.Fatalf("existing connection did not seed peer version: %v, %v", bootstrap.Connections, err)
	}
	if runtime.GOOS == "windows" {
		waitForPeer(t, "the native TCP connection to match a real Windows socket", func() bool {
			result, err := a.Action(ctx, Request{Action: "inspect_exit", DeviceID: b.device})
			evidence, ok := result.(ExitObservation)
			return err == nil && ok && evidence.Channel == "tcp" && evidence.TargetIP == "127.0.0.1" &&
				evidence.TCP && evidence.Exit == "loopback" && evidence.PID != 0
		})
	}
	localName := "办公电脑"
	peerName := "同步节点"
	renamed := action(b, Request{Action: "rename_device", DeviceID: b.device, Label: " " + localName + " "}).(Snapshot)
	if renamed.Device != b.device || renamed.DeviceName != localName {
		t.Fatalf("renaming the local device returned identity %q and name %q", renamed.Device, renamed.DeviceName)
	}
	renamed = action(b, Request{Action: "rename_device", DeviceID: a.device, Label: peerName}).(Snapshot)
	checkNames := func(snapshot Snapshot) bool {
		return snapshot.DeviceName == localName && slices.ContainsFunc(snapshot.Devices, func(device Device) bool {
			return device.ID == a.device && device.Name == peerName
		})
	}
	if !checkNames(renamed) {
		t.Fatal("the device list did not pick up the new names")
	}
	if _, err := b.Action(ctx, Request{Action: "rename_device", DeviceID: a.device, Label: "bad\nname"}); err == nil {
		t.Fatal("accepted a multiline device name")
	}
	newOffer := func(path string) string {
		t.Helper()
		id := action(a, Request{Action: "add_space", Path: path}).(AddSpaceResult).SpaceID
		if !regexp.MustCompile(`^sp-[a-z2-7]{12}$`).MatchString(id) {
			t.Fatalf("unexpected generated Folder ID %q", id)
		}
		action(a, Request{Action: "share_space", ID: id, DeviceID: b.device})
		waitForPeer(t, "pending Folder ID "+id, func() bool {
			return slices.ContainsFunc(b.Snapshot(ctx).Invitations, func(offer Invitation) bool { return offer.FolderID == id && offer.DeviceID == a.device })
		})
		return id
	}
	accept := func(id, path string) {
		t.Helper()
		action(b, Request{Action: "accept_space", ID: id, Path: path, DeviceID: a.device})
	}
	aPath, bPath := blank("a-files"), blank("b-files")
	copyFile(aPath, "a.txt", "from A")
	shared := newOffer(aPath)
	configured := action(a, Request{Action: "set_scan_options", ID: shared, Watcher: new(false), ScanEvery: new(127)}).(Snapshot)
	if !slices.ContainsFunc(configured.Spaces, func(space Space) bool {
		return space.ID == shared && space.Watcher != nil && !*space.Watcher && space.ScanEvery != nil && *space.ScanEvery == 127
	}) {
		t.Fatal("scan options did not read back from the engine")
	}
	action(a, Request{Action: "set_scan_options", ID: shared, Watcher: new(true), ScanEvery: new(3600)})
	previous := action(a, Request{Action: "space_ignores", ID: shared}).([]string)
	updated := action(a, Request{Action: "space_ignores", ID: shared, Previous: previous, Ignore: []string{"*.m4-test"}}).([]string)
	if !slices.Equal(updated, []string{markerIgnore, "*.m4-test"}) {
		t.Fatalf("ignore changes did not preserve the application marker: %v", updated)
	}
	if _, err := a.Action(ctx, Request{Action: "space_ignores", ID: shared, Previous: updated, Ignore: []string{"["}}); err == nil {
		t.Fatal("accepted a malformed ignore pattern")
	}
	readBack := action(a, Request{Action: "space_ignores", ID: shared}).([]string)
	if !slices.Equal(readBack, updated) {
		t.Fatalf("invalid input changed the previous rules: %v", readBack)
	}
	busyDir := blank("nonempty")
	copyFile(busyDir, "own.txt", "existing")
	if _, err := b.Action(ctx, Request{Action: "accept_space", ID: shared, Path: busyDir, DeviceID: a.device}); err == nil {
		t.Fatal("accepted a nonempty directory")
	}
	transport := b.client.Transport
	b.client.Transport = testRoundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Method == "PATCH" && strings.HasSuffix(request.URL.Path, "/"+shared) {
			return nil, errors.New("simulated interruption before accepting marker config")
		}
		return transport.RoundTrip(request)
	})
	if _, err := b.Action(ctx, Request{Action: "accept_space", ID: shared, Path: bPath, DeviceID: a.device}); err == nil {
		t.Fatal("accepted a share before the marker was ready")
	}
	b.client.Transport = transport
	if staged, err := b.find(ctx, shared); err != nil || !staged.Paused || staged.MarkerName != pendingMarker {
		t.Fatalf("interrupted acceptance did not stay paused: %v", err)
	}
	copyFile(bPath, "user-added.txt", "existing local content")
	if _, err := b.Action(ctx, Request{Action: "accept_space", ID: shared, Path: bPath, DeviceID: a.device}); err == nil {
		t.Fatal("resumed staged acceptance in a directory containing user files")
	}
	if err := os.Remove(filepath.Join(bPath, "user-added.txt")); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, b)
	accept(shared, bPath)
	accept(shared, bPath)
	for m, path := range map[*Manager]string{a: aPath, b: bPath} {
		space, err := m.find(ctx, shared)
		if err != nil || space.MarkerName != spaceMarker || space.Paused || !fileIs(path, filepath.Join(spaceMarker, markerOwner), m.markerSignature()) {
			t.Fatalf("new or accepted space marker was not active: %v", err)
		}
		if _, err := os.Stat(filepath.Join(path, legacyMarker)); !os.IsNotExist(err) {
			t.Fatalf("new space unexpectedly created a legacy marker: %v", err)
		}
	}
	copyFile(filepath.Join(aPath, spaceMarker), "only-on-a.txt", "local marker payload")
	for _, dir := range []string{".git", ".obsidian"} {
		if err := os.Mkdir(filepath.Join(aPath, dir), 0700); err != nil {
			t.Fatal(err)
		}
		copyFile(aPath, filepath.Join(dir, "sample.txt"), "ordinary dot directory")
	}
	if dir, readOnly, err := a.NoteLocation(ctx, shared); err != nil || readOnly || !strings.EqualFold(dir, aPath) {
		t.Fatalf("note location unavailable: %v", err)
	}
	copyFile(aPath, ".synccat-note.bin", "opaque test file")
	copyFile(aPath, "after-marker.txt", "ordinary file")
	action(a, Request{Action: "scan", ID: shared})
	waitForPeer(t, "A to B transfer", func() bool { return fileIs(bPath, "a.txt", "from A") })
	waitForPeer(t, "note file reaches receiving space", func() bool { return fileIs(bPath, ".synccat-note.bin", "opaque test file") })
	waitForPeer(t, "ordinary transfer after writing marker payload", func() bool { return fileIs(bPath, "after-marker.txt", "ordinary file") })
	for _, dir := range []string{".git", ".obsidian"} {
		waitForPeer(t, "transfer of "+dir, func() bool {
			return fileIs(bPath, filepath.Join(dir, "sample.txt"), "ordinary dot directory")
		})
	}
	if _, err := os.Stat(filepath.Join(bPath, spaceMarker, "only-on-a.txt")); !os.IsNotExist(err) {
		t.Fatalf("local marker content appeared on the peer: %v", err)
	}
	waitForPeer(t, "A sees B holding the current file and a stable complete index", func() bool {
		info, err := os.Stat(filepath.Join(aPath, "a.txt"))
		if err != nil {
			return false
		}
		result := a.FileAvailability(ctx, shared, "a.txt", info)
		return result.Devices[b.device] == "available" && a.checkProgress(ctx, shared, b.device).State == "complete"
	})
	copyFile(bPath, "b.txt", "from B")
	action(b, Request{Action: "scan", ID: shared})
	waitForPeer(t, "B to A transfer", func() bool { return fileIs(aPath, "b.txt", "from B") })

	if _, err := a.TransferLimits(ctx, "", &RateLimits{Upload: 128}); err != nil {
		t.Fatal(err)
	}
	if err := b.rest(ctx, "PATCH", "config/options", map[string]int{"progressUpdateIntervalS": 1}, nil); err != nil {
		t.Fatal(err)
	}
	var sendingIcon, receivingIcon trayMonitor
	sendingIcon.sample(ctx, a.engineAPI, a.CaptureObservation())
	receivingIcon.sample(ctx, b.engineAPI, b.CaptureObservation())
	queued := make([]byte, 2<<20)
	if _, err := rand.Read(queued); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aPath, "queue.bin"), queued, 0600); err != nil {
		t.Fatal(err)
	}
	action(a, Request{Action: "scan", ID: shared})
	waitForPeer(t, "file queue observes both transfer directions", func() bool {
		receiving, receiveErr := b.ActivityQueue(ctx, nil)
		sending, sendErr := a.QueueWithProgress(ctx, nil, true)
		return receiveErr == nil && sendErr == nil &&
			slices.ContainsFunc(receiving.Items, func(item QueueFile) bool {
				return item.Space == shared && item.Path == "queue.bin" && item.Direction == "receive" &&
					item.Size != nil && *item.Size == int64(len(queued))
			}) &&
			slices.ContainsFunc(sending.Items, func(item QueueFile) bool {
				return item.Space == shared && item.Path == "queue.bin" && item.Direction == "send" && item.Device == b.device
			})
	})
	waitForPeer(t, "receiving file shows progress and an observed transfer rate", func() bool {
		queue, err := b.ActivityQueue(ctx, nil)
		return err == nil && slices.ContainsFunc(queue.Items, func(item QueueFile) bool {
			return item.Space == shared && item.Path == "queue.bin" && item.Direction == "receive" &&
				item.Done != nil && *item.Done > 0 && item.Rate != nil && *item.Rate > 0
		})
	})
	reported, _ := a.QueueWithProgress(ctx, nil, true)
	for _, item := range reported.Items {
		if item.Path == "queue.bin" && item.Device == b.device {
			t.Log("peer reported blocks", item.RemoteBlocks)
		}
	}
	if send, receive := sendingIcon.sample(ctx, a.engineAPI, a.CaptureObservation()), receivingIcon.sample(ctx, b.engineAPI, b.CaptureObservation()); send != "upload" || receive != "download" {
		t.Fatalf("tray indicators during file transfer: sender %s, receiver %s", send, receive)
	}
	hidden, err := b.ActivityQueue(ctx, func(_ context.Context, space Space) (bool, error) { return space.ID != shared, nil })
	if err != nil || slices.ContainsFunc(hidden.Items, func(item QueueFile) bool { return item.Space == shared }) {
		t.Fatalf("excluded space appeared in queue: %v, %v", hidden, err)
	}
	if _, err := a.TransferLimits(ctx, "", &RateLimits{}); err != nil {
		t.Fatal(err)
	}
	waitForPeer(t, "queued file completed", func() bool { return fileIs(bPath, "queue.bin", string(queued)) })
	waitForPeer(t, "sender observes the peer caught up", func() bool {
		for _, space := range a.Snapshot(ctx).Spaces {
			if space.ID == shared && len(space.Peers) == 1 {
				p := space.Peers[0]
				return !p.Stale && p.State == "valid" && p.NeedItems != nil && *p.NeedItems == 0 &&
					p.NeedDeletes != nil && *p.NeedDeletes == 0 && p.Completion != nil && *p.Completion == 100
			}
		}
		return false
	})
	_, _, batch, readErr := a.CaptureActivity()(ctx, senderGen, senderCursor)
	if readErr != nil || !slices.ContainsFunc(batch.Progress, func(e ProgressEvent) bool {
		return e.Device == b.device && e.Space == shared && e.State == "pending" && e.Sequence != nil
	}) {
		t.Fatalf("sender missing pending batch: %v, events: %+v", readErr, batch.Progress)
	}
	t.Logf("2 MiB transfer verified byte-for-byte, SHA-256 %x, peer completion 100%%", sha256.Sum256(queued))

	// Use the same API as the desktop and server. In particular the fixture
	// must not enable LAN limiting itself. Each file uses unique blocks.
	var options struct{ LimitBandwidthInLan bool }
	if err := a.rest(ctx, "GET", "config/options", nil, &options); err != nil || !options.LimitBandwidthInLan {
		t.Fatalf("limits do not cover the loopback bridge: %v", err)
	}
	for _, sample := range []struct {
		name           string
		global, device int
		download       bool
	}{
		{"global", 256, 0, false}, {"peer", 0, 256, false}, {"both", 512, 256, false},
		{"receive-global", 256, 0, true}, {"receive-peer", 0, 256, true}, {"receive-both", 512, 256, true},
		{"unlimited", 0, 0, false},
	} {
		global, device := RateLimits{Upload: sample.global}, RateLimits{Upload: sample.device}
		sender, receiver := a, b
		src, dst := aPath, bPath
		if sample.download {
			global, device = RateLimits{Download: sample.global}, RateLimits{Download: sample.device}
			sender, receiver = b, a
			src, dst = bPath, aPath
		}
		if rates, err := a.TransferLimits(ctx, "", &global); err != nil || rates != global {
			t.Fatalf("global rate: %v %v", rates, err)
		}
		if sample.global > 0 && sample.device > 0 {
			if policy, err := a.ServicePeerPolicy(ctx, b.device, &PeerPolicy{Address: bAddr, RateLimits: device}); err != nil || policy.RateLimits != device {
				t.Fatalf("service peer rate: %v %v", policy, err)
			}
		} else if rates, err := a.TransferLimits(ctx, b.device, &device); err != nil || rates != device {
			t.Fatalf("peer rate: %v %v", rates, err)
		}
		if _, err := rand.Read(queued); err != nil {
			t.Fatal(err)
		}
		path := sample.name + ".bin"
		before, err := sender.connections(ctx)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		copyFile(src, path, string(queued))
		action(sender, Request{Action: "scan", ID: shared})
		waitForPeer(t, path, func() bool { return fileIs(dst, path, string(queued)) })
		elapsed := time.Since(start)
		after, err := sender.connections(ctx)
		if err != nil {
			t.Fatal(err)
		}
		peer := after.Connections[receiver.device]
		delta := peer.OutBytes - before.Connections[receiver.device].OutBytes
		t.Logf("%s global=%d peer=%d KiB/s via %s sent=%d elapsed=%v sha256=%x", path, sample.global, sample.device, peer.Type, delta, elapsed, sha256.Sum256(queued))
		// Allow an initial burst, but reject the ~4 s expected from a 512-only limit.
		if delta < int64(len(queued)) || (sample.global+sample.device > 0 && elapsed < 5*time.Second) {
			t.Fatalf("unexpected transfer volume or limits not applied to %s", path)
		}
	}

	// Engine history applies to incoming changes. It must not depend on an
	// application archive or an open management window.
	if err := b.SetSimpleVersioning(ctx, shared, 1); err != nil {
		t.Fatal(err)
	}
	for i, content := range []string{"first", "second revision", "third revision data"} {
		copyFile(aPath, "history.txt", content)
		action(a, Request{Action: "scan", ID: shared})
		waitForPeer(t, "versioned transfer", func() bool { return fileIs(bPath, "history.txt", content) })
		if i == 0 {
			continue
		}
		want := []int64{0, 5, 15}[i]
		waitForPeer(t, "only the previous incoming revision retained", func() bool {
			history, err := b.FileVersions(ctx, shared)
			items := history["history.txt"]
			return err == nil && len(items) == 1 && items[0].Size == want
		})
	}
	t.Log("engine keep=1 retained one 15-byte revision after two replacements")
	if err := b.SetSimpleVersioning(ctx, shared, 0); err != nil {
		t.Fatal(err)
	}

	var destination *string
	if parent := os.Getenv("SYNCCAT_TEST_ARCHIVE_PARENT"); parent != "" {
		base, err := os.MkdirTemp(parent, "synccat-archive-peer-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(base) })
		destination = &base
	}
	for _, kind := range []string{"staggered", "trashcan"} {
		previous, err := b.SpaceVersionSettings(ctx, shared, nil)
		if err != nil {
			t.Fatal(err)
		}
		next, err := b.SpaceVersionSettings(ctx, shared, &VersionSettings{Strategy: kind, Days: 30, Previous: previous.Previous, Archive: destination})
		if err != nil {
			t.Fatal(err)
		}
		name := kind + ".txt"
		for _, content := range []string{"previous", "replacement content"} {
			copyFile(aPath, name, content)
			action(a, Request{Action: "scan_path", ID: shared, Sub: name})
			waitForPeer(t, "scoped versioned transfer "+kind, func() bool { return fileIs(bPath, name, content) })
		}
		waitForPeer(t, "previous version retained "+kind, func() bool {
			history, e := b.FileVersions(ctx, shared)
			return e == nil && len(history[name]) == 1 && history[name][0].Size == 8
		})
		if destination != nil {
			dir := filepath.Join(*destination, archiveLeaf(shared), "versions")
			entries, e := os.ReadDir(dir)
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), kind) {
					raw, e := os.ReadFile(filepath.Join(dir, entry.Name()))
					if e == nil && string(raw) == "previous" {
						found = true
					}
				}
			}
			if !found {
				t.Fatal("missing prior bytes on archive volume")
			}
		}
		original := ""
		if _, err = b.SpaceVersionSettings(ctx, shared, &VersionSettings{Strategy: "off", Previous: next.Previous, Archive: &original}); err != nil {
			t.Fatal(err)
		}
		t.Log(kind, "retained previous incoming file")
	}
	rejected := newOffer(blank("rejected"))
	action(b, Request{Action: "reject_space", ID: rejected, DeviceID: a.device})
	ignored, err := b.deviceConfig(ctx, a.device)
	if err != nil || !ignored.rejected(rejected) {
		t.Fatal("rejection was not persisted in the managed engine", err)
	}
	withdrawing, stopped := newOffer(blank("withdrawn")), newOffer(blank("a-stopped"))
	stoppedPath := blank("b-stopped")
	accept(stopped, stoppedPath)
	copyFile(filepath.Join(root, "a-stopped"), "old.txt", "retain")
	action(a, Request{Action: "scan", ID: stopped})
	waitForPeer(t, "second share starts", func() bool { return fileIs(stoppedPath, "old.txt", "retain") })

	_ = a.Snapshot(ctx)
	bID := b.device
	b.stop()
	waitForPeer(t, "previous progress observed while offline", func() bool {
		for _, space := range a.Snapshot(ctx).Spaces {
			if space.ID == shared && len(space.Peers) == 1 && space.Peers[0].Stale && space.Peers[0].ObservedAt != "" {
				return true
			}
		}
		return false
	})
	for _, id := range []string{withdrawing, stopped} {
		action(a, Request{Action: "stop_sharing", ID: id, DeviceID: bID})
	}
	copyFile(filepath.Join(root, "a-stopped"), "later.txt", "do not send")
	action(a, Request{Action: "scan", ID: stopped})
	copyFile(aPath, "offline.txt", "catch up")
	action(a, Request{Action: "scan", ID: shared})
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, b)
	waitForPeer(t, "reconnection and catch-up", func() bool { return fileIs(bPath, "offline.txt", "catch up") })
	if !fileIs(stoppedPath, "old.txt", "retain") || fileIs(stoppedPath, "later.txt", "do not send") {
		t.Fatal("stopping one share affected existing data or sent new data")
	}
	for _, invite := range b.Snapshot(ctx).Invitations {
		if invite.FolderID == rejected || invite.FolderID == withdrawing {
			t.Fatal("closed invitation returned after reconnect", invite.FolderID)
		}
	}
	if _, err := b.Action(ctx, Request{Action: "accept_space", ID: withdrawing, Path: blank("cannot-accept"), DeviceID: a.device}); err == nil {
		t.Fatal("accepted an invitation the sender withdrew")
	}
	paused := true
	action(a, Request{Action: "set_device_paused", DeviceID: b.device, Paused: &paused})
	if devices := a.Snapshot(ctx).Devices; len(devices) != 1 || !devices[0].Paused {
		t.Fatal("paused device state not read back")
	}
	waitForPeer(t, "both nodes disconnected before concurrent edits", func() bool {
		for _, manager := range []*Manager{a, b} {
			devices := manager.Snapshot(ctx).Devices
			if len(devices) != 1 || devices[0].Connected == nil || *devices[0].Connected {
				return false
			}
		}
		return true
	})
	// The filtered event stream only starts when its first reader subscribes.
	conflictReaders := []ActivityReader{a.CaptureActivity(), b.CaptureActivity()}
	for _, read := range conflictReaders {
		if _, _, _, err := read(ctx, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	// Both nodes start with the same b.txt. Index distinct revisions while offline.
	copyFile(aPath, "b.txt", "revision by A")
	copyFile(bPath, "b.txt", "independent revision by B")
	for _, manager := range []*Manager{a, b} {
		action(manager, Request{Action: "scan", ID: shared})
	}
	paused = false
	action(a, Request{Action: "set_device_paused", DeviceID: b.device, Paused: &paused})
	waitForPeer(t, "resumed device", connected)
	var conflictName string
	waitForPeer(t, "original and conflict copy converge on both nodes", func() bool {
		files, err := os.ReadDir(aPath)
		if err != nil {
			return false
		}
		for _, file := range files {
			if !strings.HasPrefix(file.Name(), "b.sync-conflict-") || !strings.HasSuffix(file.Name(), ".txt") {
				continue
			}
			winner, other := "revision by A", "independent revision by B"
			if fileIs(aPath, "b.txt", other) {
				winner, other = other, winner
			}
			conflictName = file.Name()
			return fileIs(aPath, "b.txt", winner) && fileIs(bPath, "b.txt", winner) &&
				fileIs(aPath, file.Name(), other) && fileIs(bPath, file.Name(), other)
		}
		return false
	})
	for _, read := range conflictReaders {
		var engine int64
		var cursor int
		waitForPeer(t, "conflict copy is discoverable in file activity", func() bool {
			var batch ActivityBatch
			var err error
			engine, cursor, batch, err = read(ctx, engine, cursor)
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(batch.Files, func(event FileEvent) bool {
				return event.Space == shared && event.Path == conflictName &&
					(event.Action == "added" || event.Action == "modified")
			})
		})
	}

	sendPath, sendRemote := blank("send-only"), blank("receive-from-send-only")
	sendFolder := action(a, Request{Action: "add_space", Path: sendPath}).(AddSpaceResult).SpaceID
	action(a, Request{Action: "set_space_mode", ID: sendFolder, Mode: modeSend})
	action(a, Request{Action: "share_space", ID: sendFolder, DeviceID: b.device})
	awaitOffer := func(id string) {
		t.Helper()
		waitForPeer(t, "pending share "+id, func() bool {
			return slices.ContainsFunc(b.Snapshot(ctx).Invitations, func(offer Invitation) bool { return offer.FolderID == id })
		})
	}
	awaitOffer(sendFolder)
	accept(sendFolder, sendRemote)
	copyFile(sendPath, "sent.txt", "outbound")
	action(a, Request{Action: "scan", ID: sendFolder})
	waitForPeer(t, "send-only transmits outbound files", func() bool { return fileIs(sendRemote, "sent.txt", "outbound") })
	copyFile(sendRemote, "inbound.txt", "keep remote")
	action(b, Request{Action: "scan", ID: sendFolder})
	waitForPeer(t, "send-only engine sees the peer version", func() bool {
		var item struct{ Global *struct{} }
		err := a.rest(ctx, "GET", "db/file?"+url.Values{"folder": {sendFolder}, "file": {"inbound.txt"}}.Encode(), nil, &item)
		return err == nil && item.Global != nil
	})
	if _, err := os.Stat(filepath.Join(sendPath, "inbound.txt")); !os.IsNotExist(err) {
		t.Fatalf("send-only applied a remote change: %v", err)
	}

	receiveSource, receivePath := blank("receive-source"), blank("receive-only")
	receiveFolder := newOffer(receiveSource)
	action(b, Request{Action: "accept_space", ID: receiveFolder, Path: receivePath, DeviceID: a.device, Mode: modeReceive})
	copyFile(receiveSource, "shared.txt", "incoming")
	action(a, Request{Action: "scan", ID: receiveFolder})
	waitForPeer(t, "receive-only accepts incoming data", func() bool { return fileIs(receivePath, "shared.txt", "incoming") })
	copyFile(receivePath, "local.txt", "stay local")
	action(b, Request{Action: "scan", ID: receiveFolder})
	waitForPeer(t, "receive-only indexes its local change separately", func() bool {
		var status struct{ ReceiveOnlyChangedFiles int }
		return b.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(receiveFolder), nil, &status) == nil && status.ReceiveOnlyChangedFiles > 0
	})
	if _, err := os.Stat(filepath.Join(receiveSource, "local.txt")); !os.IsNotExist(err) {
		t.Fatalf("receive-only published a local change: %v", err)
	}
	for _, attempt := range []struct {
		manager *Manager
		mode    string
	}{{a, modeReceive}, {b, modeTwoWay}} {
		if _, err := attempt.manager.Action(ctx, Request{Action: "set_space_mode", ID: receiveFolder, Mode: attempt.mode}); err == nil {
			t.Fatal("changed the fixed receive mode in place")
		}
	}
	action(b, Request{Action: "remove_space", ID: receiveFolder})
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, b)
	if !checkNames(b.Snapshot(ctx)) {
		t.Fatal("custom device names did not persist across restart")
	}
	if host, err := os.Hostname(); err == nil {
		cleared := action(b, Request{Action: "rename_device", DeviceID: b.device}).(Snapshot)
		if cleared.DeviceName != host {
			t.Fatalf("clearing the local name returned %q, want %q", cleared.DeviceName, host)
		}
	}
	awaitOffer(receiveFolder)
	rejoined := blank("rejoined-empty")
	accept(receiveFolder, rejoined)
	waitForPeer(t, "same Folder ID rejoined from an empty directory", func() bool { return fileIs(rejoined, "shared.txt", "incoming") })
	if !fileIs(receivePath, "local.txt", "stay local") {
		t.Fatal("detaching and rejoining altered old local files")
	}

	action(a, Request{Action: "remove_device", DeviceID: b.device})
	if len(a.Snapshot(ctx).Devices) != 0 || !fileIs(aPath, "a.txt", "from A") {
		t.Fatal("removal altered device configuration or original files")
	}
}
