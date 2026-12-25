package syncthing

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptedReplica(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	ctx := context.Background()
	root := t.TempDir()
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
	register := func(m, other *Manager, addr string) {
		t.Helper()
		action(m, Request{Action: "add_device", DeviceID: strings.ToLower(strings.ReplaceAll(other.device, "-", "")), Label: "对端"})
		// Supply the loopback endpoint as a fixture after using the production pairing entry point.
		if err := m.rest(ctx, "PATCH", "config/devices/"+url.PathEscape(other.device), map[string][]string{"addresses": {addr}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	register(a, b, bAddr)
	register(b, a, aAddr)
	connected := func() bool {
		snapshot := a.Snapshot(ctx)
		return len(snapshot.Devices) == 1 && snapshot.Devices[0].Connected != nil && *snapshot.Devices[0].Connected && snapshot.Devices[0].Path == "tcp"
	}
	waitForPeer(t, "native TCP pairing", connected)

	src, dest := blank("plain"), blank("cipher")
	copyFile(src, "test.txt", "demo only")
	id := action(a, Request{Action: "add_space", Path: src}).(AddSpaceResult).SpaceID
	q := Request{ID: id, DeviceID: b.device, Path: filepath.Join(src, "unsafe.json"), Sub: "share"}
	if _, err := a.ReplicaKey(ctx, q); err == nil {
		t.Fatal("export into synced folder")
	}
	q.Path = filepath.Join(root, "key.json")
	if _, err := a.ReplicaKey(ctx, q); err != nil {
		t.Fatal(err)
	}
	q.Sub = "verify"
	if _, err := a.ReplicaKey(ctx, q); err != nil {
		t.Fatal(err)
	}
	key, err := readRecovery(q.Path)
	if err != nil {
		t.Fatal(err)
	}
	q.Sub, q.Path = "export", filepath.Join(root, "reexport.json")
	if _, err := a.ReplicaKey(ctx, q); err != nil {
		t.Fatal(err)
	}
	exported, err := readRecovery(q.Path)
	if err != nil || exported != key {
		t.Fatal("re-export mismatch")
	}
	q.Sub = "verify"
	copyFile(root, "reexport.json", "{}")
	if _, err := a.ReplicaKey(ctx, q); err == nil {
		t.Fatal("invalid recovery accepted")
	}
	snapshot, _ := json.Marshal(a.Snapshot(ctx))
	if !bytes.Contains(snapshot, []byte(`"encrypted":true`)) {
		t.Fatal("missing encryption status")
	}
	if bytes.Contains(snapshot, []byte(key.Password)) {
		t.Fatal("credential in snapshot")
	}
	waitForPeer(t, "encrypted invitation", func() bool {
		for _, v := range b.Snapshot(ctx).Invitations {
			if v.FolderID == id {
				return v.Encrypted && !v.RemoteEncrypted
			}
		}
		return false
	})
	accept := Request{Action: "accept_space", ID: id, DeviceID: a.device, Path: dest}
	if _, err := b.Action(ctx, accept); err == nil {
		t.Fatal("plaintext downgrade")
	}
	accept.Mode = "receiveencrypted"
	action(b, accept)
	if fileIs(dest, "test.txt", "demo only") {
		t.Fatal("plaintext exposed")
	}
	if _, err := b.Action(ctx, Request{Action: "space_path", ID: id}); err == nil {
		t.Fatal("encrypted receiver accessible")
	}
	if _, _, err := b.NoteLocation(ctx, id); err == nil {
		t.Fatal("encrypted receiver note available")
	}
	out := blank("restore")
	copyFile(src, "after.txt", "after")
	action(a, Request{Action: "scan", ID: id})
	waitForPeer(t, "ciphertext", func() bool {
		var status struct{ LocalFiles int }
		b.rest(ctx, "GET", "db/status?folder="+id, nil, &status)
		return status.LocalFiles == 2
	})
	if fileIs(dest, "test.txt", "demo only") {
		t.Fatal("plaintext in replica")
	}
	cmd := a.command(ctx, "decrypt", "--folder-id="+id, "--to="+out, dest)
	cmd.Env = append(cmd.Env, "FOLDER_PASSWORD="+key.Password)
	if err := cmd.Run(); err != nil || !fileIs(out, "test.txt", "demo only") || !fileIs(out, "after.txt", "after") {
		t.Fatal("offline recovery failed")
	}
}
