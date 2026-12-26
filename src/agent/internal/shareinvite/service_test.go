package shareinvite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestInvitePasswordAndExpiry(t *testing.T) {
	now := time.Now()
	s := New(nil, make(chan struct{}, 1), "", "", Tailnet{})
	s.now = func() time.Time { return now }
	token := sha256.Sum256([]byte("fixture"))
	salt := []byte("fixture")
	hash, err := passwordHash("0007", salt)
	if err != nil {
		t.Fatal(err)
	}
	r := &record{info: Info{Expires: now.Add(linkLifetime)}, salt: salt, password: hash}
	s.links[token] = r
	test := func(pin, id string, want error) {
		t.Helper()
		_, err := s.redeem(t.Context(), token, "inspect", claim{Password: pin, Attempt: id}, netip.Addr{})
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	for _, pin := range []string{"", "7", "12345", "ab00", " 007", "０００７"} {
		if validPassword(pin) {
			t.Fatal("accepted invalid PIN")
		}
		test(pin, randomID(), errPassword)
	}
	for range 4 {
		id := randomID()
		test("0008", id, errPassword)
		test("0008", id, errPassword)
		test("0007", id, errPassword)
		test("0007", randomID(), nil)
		now = now.Add(15 * time.Minute)
	}
	test("0008", randomID(), errLimited)
	test("0007", randomID(), errExpired)
	now = now.Add(time.Minute)
	test("0007", randomID(), errExpired)
	s.links[token] = &record{info: Info{Expires: now.Add(linkLifetime)}, salt: salt, password: hash}
	now = now.Add(2*time.Hour - time.Nanosecond)
	test("0007", randomID(), nil)
	now = now.Add(time.Nanosecond)
	test("0007", randomID(), errExpired)
}

func TestInvitationAdvertisesTheSyncPortOfItsNetwork(t *testing.T) {
	s := New(nil, make(chan struct{}, 1), "", "", Tailnet{SyncPort: 22000})
	key := sha256.Sum256([]byte("route fixture"))
	s.links[key] = &record{info: Info{Expires: time.Now().Add(lifetime), Port: 57123}}
	ordinary, err := s.redeem(t.Context(), key, "inspect", claim{}, netip.Addr{})
	if err != nil || ordinary.Port != 57123 {
		t.Fatalf("native endpoint: %+v, %v", ordinary, err)
	}
	tail, err := s.redeem(t.Context(), key, "inspect", claim{}, netip.MustParseAddr("100.64.0.42"))
	if err != nil || tail.Port != 22000 {
		t.Fatalf("Tailnet endpoint: %+v, %v", tail, err)
	}
}

func waitFor(t *testing.T, description string, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(28 * time.Second)
	for time.Now().Before(deadline) {
		if predicate() {
			return
		}
		time.Sleep(140 * time.Millisecond)
	}
	t.Fatal(description)
}

func testNode(t *testing.T, binary string) (*syncthing.Manager, *Service) {
	return inviteNode(t, binary, "")
}

func inviteNode(t *testing.T, binary, host string) (*syncthing.Manager, *Service) {
	return configuredInviteNode(t, binary, host, "", "")
}

func configuredInviteNode(t *testing.T, binary, host, relay, discovery string) (*syncthing.Manager, *Service) {
	t.Helper()
	// Bootstrap a disposable profile, then give its native TCP listener an
	// explicit port. The invitation supplies the address. LAN broadcasts,
	// public discovery and relays must not be prerequisites for these tests.
	root := t.TempDir()
	version := os.Getenv("SYNCCAT_TEST_ENGINE_VERSION")
	setup, err := syncthing.New(binary, root, "test", version)
	if err != nil {
		t.Fatal(err)
	}
	err = setup.Start(t.Context())
	setup.Close()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	addr := "tcp://" + net.JoinHostPort(host, strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	listener.Close()
	file := filepath.Join(root, "managed-engine", "config.xml")
	cfg, err := os.ReadFile(file)
	const initial = "tcp://127.0.0.1:0"
	if err != nil || bytes.Count(cfg, []byte(initial)) != 1 {
		t.Fatal("expected a local-only profile before the first snapshot")
	}
	if relay != "" {
		addr = relay
		if discovery != "" {
			d := strings.ReplaceAll(discovery, "&", "&amp;")
			cfg = bytes.Replace(cfg, []byte("<globalAnnounceEnabled>false</globalAnnounceEnabled>"), []byte("<globalAnnounceEnabled>true</globalAnnounceEnabled><globalAnnounceServer>"+d+"</globalAnnounceServer>"), 1)
		}
		cfg = bytes.Replace(cfg, []byte("<relaysEnabled>false</relaysEnabled>"), []byte("<relaysEnabled>true</relaysEnabled>"), 1)
	}
	if err := os.WriteFile(file, bytes.Replace(cfg, []byte(initial), []byte(addr), 1), 0600); err != nil {
		t.Fatal(err)
	}
	node, err := syncthing.New(binary, root, "test", version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(node.Close)
	if err := node.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := New(node, make(chan struct{}, 1), "", "", Tailnet{})
	t.Cleanup(service.Close)
	waitFor(t, "engine startup", func() bool { return node.Snapshot(t.Context()).State == "ready" })
	return node, service
}

func TestInviteJoinsAnUnpairedDeviceAndSyncs(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION for real synchronization")
	}
	ctx := t.Context()
	source, sender := testNode(t, binary)
	receiver, receiving := testNode(t, binary)
	sourceDirectory, receiveDirectory := t.TempDir(), t.TempDir()
	added, err := source.Action(ctx, syncthing.Request{Action: "add_space", Path: sourceDirectory})
	if err != nil {
		t.Fatal(err)
	}
	folder := added.(syncthing.AddSpaceResult).SpaceID
	create := Request{Action: "create", FolderID: folder, Mode: "sendreceive", Password: "1792"}
	first, err := sender.create(ctx, create)
	if err != nil {
		if err.Error() == "当前没有可用于邀请的局域网或 Tailnet 地址。" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	if _, err := sender.Command(ctx, Request{Action: "revoke", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	if _, err := receiving.Command(ctx, Request{Action: "inspect", Link: first.Link, Password: "1792"}); !errors.Is(err, errExpired) {
		t.Fatalf("revoked invite returned %v", err)
	}
	published, err := sender.create(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := receiving.remote(ctx, published.Link)
	if err != nil {
		t.Fatal(err)
	}
	if len(source.Snapshot(ctx).Devices) != 0 || len(receiver.Snapshot(ctx).Devices) != 0 {
		t.Fatal("expected two unpaired devices")
	}
	if _, err := receiving.Command(ctx, Request{Action: "inspect", Link: published.Link, Password: "1111"}); !errors.Is(err, errPassword) {
		t.Fatalf("invalid PIN returned %v", err)
	}
	receiverID, pair, err := receiver.InviteIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	forged := claim{Operation: "claim", Receipt: randomID(), Password: "1792", Attempt: randomID(), Device: receiverID, Certificate: pair.Certificate[0], Token: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	if err := forged.sign(remote.link.Issuer, pair); err != nil {
		t.Fatal(err)
	}
	forged.Token = remote.link.Token
	digest, _ := decodeToken(remote.link.Token)
	if _, err := sender.redeem(ctx, digest, "claim", forged, netip.Addr{}); !errors.Is(err, errProof) {
		t.Fatalf("proof for another link returned %v", err)
	}
	join := Request{Action: "join", Link: published.Link, Password: "1792", Path: receiveDirectory}
	for attempt := range 2 {
		if id, err := receiving.join(ctx, join); err != nil || id != folder {
			t.Fatalf("join attempt %d failed: %v", attempt+1, err)
		}
	}
	receiverAction := func(req syncthing.Request) {
		t.Helper()
		if err := receiving.Local(ctx, func() error {
			_, err := receiver.Action(ctx, req)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	sourceAction := func(req syncthing.Request) {
		t.Helper()
		if err := sender.Local(ctx, func() error {
			_, err := source.Action(ctx, req)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	passFile(t, ctx, sourceDirectory, receiveDirectory, "from-source.txt", func() {
		sourceAction(syncthing.Request{Action: "scan", ID: folder})
	})
	passFile(t, ctx, receiveDirectory, sourceDirectory, "from-receiver.txt", func() {
		receiverAction(syncthing.Request{Action: "scan", ID: folder})
	})
}

func passFile(t *testing.T, ctx context.Context, from, to, name string, scan func()) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(from, name), []byte(name), 0600); err != nil {
		t.Fatal(err)
	}
	scan()
	waitFor(t, "file did not arrive: "+name, func() bool {
		file, _ := os.ReadFile(filepath.Join(to, name))
		return ctx.Err() == nil && string(file) == name
	})
}
