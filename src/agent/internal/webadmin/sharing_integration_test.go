//go:build synccat_integration

package webadmin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"synccat/agent/internal/sharing"
	st "synccat/agent/internal/syncthing"
)

// The socket stays on loopback. Only the test listener reports a private
// address. No exception for loopback is needed in the production LAN policy.
type sharingTestListener struct{ net.Listener }
type sharingTestConn struct{ net.Conn }

func (l sharingTestListener) Accept() (net.Conn, error) {
	c, e := l.Listener.Accept()
	if e != nil {
		return nil, e
	}
	return sharingTestConn{c}, nil
}
func (c sharingTestConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 168, 10, 7), Port: 41234}
}

// Exercise real, isolated Syncthing indexes, both device certificates, the
// private file transport and a receive-only desktop in one round trip.
func TestSharingEnginePeers(t *testing.T) {
	st.OptInSync(t)
	ctx := t.Context()
	nas, pc := st.NewLoopbackPeer(t, true), st.NewLoopbackPeer(t, false)
	st.PairLoopback(t, nas, pc)
	dir, e := nas.PrepareServiceSpace(ctx, "default", "project")
	if e != nil {
		t.Fatal(e)
	}
	const folder = "Docs & manuals"
	if e = os.Mkdir(filepath.Join(dir, folder), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, folder, "reference.md"), []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	id := nas.Do(t, st.Request{Action: "add_space", Path: dir}).(st.AddSpaceResult).SpaceID
	dst := st.OfferLoopback(t, nas, pc, id)
	pc.Do(t, st.Request{Action: "accept_space", ID: id, DeviceID: nas.ID, Path: dst, Mode: "receiveonly"})
	nas.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	var version string
	st.AwaitLoopback(t, "matching directory evidence", 45*time.Second, 150*time.Millisecond, func() bool {
		b, err := os.ReadFile(filepath.Join(dst, folder, "reference.md"))
		version = pc.ShareDirectoryVersion(ctx, id, folder)
		return err == nil && string(b) == "original" && version != "" && version == nas.ShareDirectoryVersion(ctx, id, folder)
	})
	host := &Console{Manager: nas.Manager, State: nas.State, Gate: make(chan struct{}, 1)}
	desk := &Console{Manager: pc.Manager, State: pc.State, Gate: make(chan struct{}, 1)}
	if e = host.OpenSharing(ctx, ""); e != nil {
		t.Fatal(e)
	}
	defer host.Sharing.Close()
	host.Sharing.credentials = activatedAuth(t, filepath.Join(nas.State, "test-auth.json"))
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	work, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() { defer close(stopped); host.Sharing.servePrivate(work, sharingTestListener{ln}, nil) }()
	defer func() { cancel(); _ = ln.Close(); <-stopped }()
	_, cert, e := pc.InviteIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	transport := &http.Transport{DisableCompression: true, DialTLSContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		if address != sharingPeerName+":443" {
			return nil, sharing.ErrDenied
		}
		var dial net.Dialer
		raw, err := dial.DialContext(ctx, "tcp4", ln.Addr().String())
		if err != nil {
			return nil, err
		}
		return desk.sharingTLS(ctx, raw, cert, id, nas.ID, nil, "")
	}}
	client := &sharingClient{space: id, device: nas.ID, nonce: randomPeerID(), route: "lan",
		member: func(ctx context.Context) bool { return pc.SharingMember(ctx, id, nas.ID) },
		client: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	defer client.close()
	request := func(cmd sharing.Command) (SharingResult, error) {
		t.Helper()
		cmd.Space = id
		q := SharingRequest{Device: nas.ID, Command: cmd}
		if cmd.Op == "login" {
			q.Username = adminName
			q.AdminPassword = testPassword
		}
		return client.control(ctx, q)
	}
	if _, e = request(sharing.Command{Op: "ai", Area: true, LimitMB: 100}); !errors.Is(e, sharing.ErrVerify) {
		t.Fatalf("unverified peer changed permissions: %v", e)
	}
	v, e := request(sharing.Command{Op: "login"})
	if e != nil || !v.Admin || v.AI || v.Created || v.LinkState != "off" {
		t.Fatalf("login or defaults: %v", e)
	}
	v, e = request(sharing.Command{Op: "share", Revision: v.Revision, Path: folder, Expected: version, Password: "sample-only"})
	if e != nil || v.LinkState != "active" {
		t.Fatalf("directory confirmation: %v", e)
	}
	v, e = request(sharing.Command{Op: "ai", Revision: v.Revision, AI: true, Area: true, LimitMB: 100, Read: []string{folder}})
	if e != nil || !v.Created || v.Used != 0 {
		t.Fatalf("enable AI: %v", e)
	}
	if v, e = request(sharing.Command{Op: "logout"}); e != nil || v.Admin || v.LinkID != "" {
		t.Fatalf("lock: %v", e)
	}

	spaces, e := pc.SharingSpaces(ctx)
	if e != nil || len(spaces) != 1 || spaces[0].Root == "" || spaces[0].ID != id {
		t.Fatalf("managed desktop marker: %v", e)
	}
	mirror := (&SharingDesk{console: desk}).mirror(spaces[0], nas.ID)
	syncWork := func() string {
		t.Helper()
		manifest, err := client.Manifest(ctx)
		if err != nil || !manifest.Ready {
			t.Fatalf("manifest: %v", err)
		}
		status := mirror.Sync(ctx, client, manifest)
		if status.State != "synced" {
			t.Fatalf("AI transfer %s: %s", status.State, status.Message)
		}
		return status.Root
	}
	local := filepath.Join(syncWork(), "meeting.md")
	if e = os.WriteFile(local, []byte("draft"), 0600); e != nil {
		t.Fatal(e)
	}
	syncWork()
	pc.Rest(t, "POST", "db/scan?folder="+id, nil, nil)
	snap := pc.Snapshot(ctx)
	if len(snap.Spaces) != 1 || snap.Spaces[0].Mode != "receiveonly" || snap.Spaces[0].LocalFiles == nil || *snap.Spaces[0].LocalFiles != 1 {
		t.Fatal("private files changed ordinary folder index, mode or count")
	}
	v, e = request(sharing.Command{Op: "login"})
	if e != nil || v.Used != 5 {
		t.Fatalf("committed size: %v", e)
	}
	v, e = request(sharing.Command{Op: "files"})
	if e != nil || len(v.Entries) != 1 || v.Entries[0].Path != "meeting.md" {
		t.Fatalf("committed file: %v", e)
	}
	if e = os.Remove(local); e != nil {
		t.Fatal(e)
	}
	syncWork()
	v, e = request(sharing.Command{Op: "status"})
	if e != nil || v.Used != 0 || len(v.Trash) != 1 {
		t.Fatalf("device delete: %v", e)
	}
	v, e = request(sharing.Command{Op: "restore", Revision: v.Revision, Version: v.Trash[0].Version})
	if e != nil || len(v.Trash) != 0 {
		t.Fatalf("restore: %v", e)
	}
	syncWork()
	if b, e := os.ReadFile(local); e != nil || string(b) != "draft" {
		t.Fatal("restored version not delivered")
	}
	if _, e = os.Stat(filepath.Join(dir, ".syncCat", sharing.WorkFolder, "meeting.md")); !os.IsNotExist(e) {
		t.Fatal("AI content reached the ordinary space")
	}
	pc.Do(t, st.Request{Action: "set_device_paused", DeviceID: nas.ID, Paused: new(true)})
	if _, e = client.Manifest(ctx); !errors.Is(e, sharing.ErrDenied) {
		t.Fatal("paused member retained access")
	}
}
