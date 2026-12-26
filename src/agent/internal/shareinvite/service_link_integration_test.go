//go:build synccat_integration

package shareinvite

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"synccat/agent/internal/syncthing"
)

func TestServiceLinkInvitation(t *testing.T) {
	syncthing.OptInSync(t)
	ctx := t.Context()
	// These fixtures use NewService with the network migration disabled.
	// Only ephemeral loopback sockets are enabled, including the mock Tailnet.
	a, b := syncthing.NewLoopbackPeer(t, true), syncthing.NewLoopbackPeer(t, true)
	sender := New(a.Manager, make(chan struct{}, 1), "https://sync.invalid", a.Files, Tailnet{})
	receiver := New(b.Manager, make(chan struct{}, 1), "", b.Files, Tailnet{})
	t.Cleanup(sender.Close)
	t.Cleanup(receiver.Close)
	connectInviteTailnet(t, sender, receiver)
	bind := func(address string) func(context.Context, *syncthing.Manager, string, netip.Addr, bool) error {
		return func(ctx context.Context, m *syncthing.Manager, device string, _ netip.Addr, _ bool) error {
			return m.WritePeerRouting(ctx, device, []string{address}, nil)
		}
	}
	sender.tailnet.Bind, receiver.tailnet.Bind = bind(b.Address), bind(a.Address)
	nas := filepath.Join(filepath.Dir(b.Files), "nas")
	if err := os.MkdirAll(filepath.Join(nas, "team", "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.ConfigureNASStorage(nas); err != nil {
		t.Fatal(err)
	}
	const pin = "0007"
	for _, dst := range []struct{ storage, directory, root string }{
		{"default", "received", b.Files}, {"nas", "team/notes", nas},
	} {
		path, err := a.PrepareServiceSpace(ctx, "default", dst.storage)
		if err != nil {
			t.Fatal(err)
		}
		folder := a.Do(t, syncthing.Request{Action: "add_space", Path: path}).(syncthing.AddSpaceResult).SpaceID
		create := Request{Action: "create", FolderID: folder, Channel: channelTS, Mode: "sendreceive", Password: pin}
		v, err := sender.Command(ctx, create)
		if err != nil {
			t.Fatal(err)
		}
		link := v.(Created).Link
		if _, err := receiver.Command(ctx, Request{Action: "inspect", Link: link, Password: pin}); err != nil {
			t.Fatal(err)
		}
		if dst.storage == "default" {
			for _, invalid := range []struct{ storage, name string }{
				{"other", "received"}, {"default", "../escape"}, {"default", "nested/path"},
				{"default", ".hidden"}, {"nas", "../escape"}, {"nas", "team/missing"},
			} {
				req := Request{Action: "join", Link: link, Password: pin, Storage: invalid.storage, Directory: invalid.name}
				if _, err := receiver.Command(ctx, req); err == nil {
					t.Fatalf("accepted invalid %s destination %q", invalid.storage, invalid.name)
				} else {
					expectFailure(t, err, "destination", "directory", channelTS)
				}
			}
			if len(a.Snapshot(ctx).Devices) != 0 || len(b.Snapshot(ctx).Spaces) != 0 {
				t.Fatal("invalid destination consumed a grant")
			}
			// Only inspect the generated routes. No DNS lookup or HTTP dial.
			checkServiceOrigins(t, sender, create)
		}
		req := Request{Action: "join", Link: link, Password: pin, Storage: dst.storage, Directory: dst.directory}
		if got, err := receiver.Command(ctx, req); err != nil || got != folder {
			t.Fatalf("service join into %s failed: %v", dst.storage, err)
		}
		want := filepath.Join(dst.root, dst.directory)
		space, _, err := b.InviteSpace(ctx, folder)
		if err != nil || space.Path != want || b.ServiceStorageRoot(space.Path) != dst.root {
			t.Fatalf("registered space outside selected %s path: %v", dst.storage, err)
		}
	}
}

func checkServiceOrigins(t *testing.T, sender *Service, create Request) {
	t.Helper()
	original := sender.origin
	defer func() { sender.origin = original }()
	for _, tc := range []struct{ channel, origin, prefix string }{
		{channelHTTPS, "https://sync.invalid", "https://sync.invalid/#invite="},
		{channelLAN, "https://192.168.20.1:8443", prefix},
	} {
		sender.origin, create.Channel = tc.origin, tc.channel
		v, err := sender.Command(t.Context(), create)
		if err != nil {
			t.Fatal(err)
		}
		link := v.(Created).Link
		p, err := parseLink(link)
		if err != nil || !strings.HasPrefix(link, tc.prefix) || p.Channel != tc.channel ||
			len(p.Endpoints) != 1 || p.Endpoints[0].Origin != tc.origin || sender.wire != nil {
			t.Fatalf("unexpected service route for %s", tc.channel)
		}
	}
	for _, origin := range []string{"", "http://192.168.20.1", "https://sync.invalid", "https://100.64.0.1"} {
		sender.origin, create.Channel = origin, channelLAN
		if _, err := sender.Command(t.Context(), create); err == nil {
			t.Fatal("generated a LAN invitation for an invalid service origin")
		}
	}
}
