package syncthing

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The test proxy accepts only a SOCKS5 CONNECT to the other isolated engine.
// It never uses a client-supplied address to dial a destination.
func localProxy(t *testing.T, destination string) (string, *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	target := netip.MustParseAddrPort(destination)
	if !target.Addr().IsLoopback() {
		t.Fatal("non-local test destination")
	}
	var transferred atomic.Int64
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				client.SetDeadline(time.Now().Add(time.Minute))
				var hello [2]byte
				if _, err := io.ReadFull(client, hello[:]); err != nil || hello[0] != 5 {
					return
				}
				methods := make([]byte, int(hello[1]))
				if _, err := io.ReadFull(client, methods); err != nil || !bytes.Contains(methods, []byte{0}) {
					return
				}
				if _, err := client.Write([]byte{5, 0}); err != nil {
					return
				}
				var request [10]byte
				if _, err := io.ReadFull(client, request[:]); err != nil || !bytes.Equal(request[:8], []byte{5, 1, 0, 1, 127, 0, 0, 1}) || binary.BigEndian.Uint16(request[8:]) != target.Port() {
					return
				}
				peer, err := net.DialTimeout("tcp4", destination, 2*time.Second)
				if err != nil {
					return
				}
				defer peer.Close()
				if _, err = client.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
					return
				}
				go func() { io.Copy(client, peer); client.Close() }()
				buf := make([]byte, 32<<10)
				for {
					n, err := client.Read(buf)
					if n > 0 {
						written, e := peer.Write(buf[:n])
						transferred.Add(int64(written))
						if e != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String(), &transferred
}

func TestExplicitProxyExit(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires the official Windows engine")
	}
	ctx := t.Context()
	t.Setenv("ALL_PROXY", "")
	t.Setenv("NO_PROXY", "")
	newPeer := func() *Manager {
		m, err := New(binary, t.TempDir(), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		m.nativeSync = false
		t.Cleanup(m.Close)
		if err = m.Start(ctx); err != nil {
			t.Fatal(err)
		}
		waitReady(t, m)
		return m
	}
	b := newPeer()
	dest, err := freeAddress()
	if err != nil {
		t.Fatal(err)
	}
	if err = b.rest(ctx, "PATCH", "config/options", map[string][]string{"listenAddresses": {"tcp://" + dest}}, nil); err != nil {
		t.Fatal(err)
	}
	proxy, count := localProxy(t, dest)
	t.Setenv("ALL_PROXY", "socks5://"+proxy)
	t.Setenv("ALL_PROXY_NO_FALLBACK", "1")
	a := newPeer()
	action := func(m *Manager, req Request) any {
		data, err := m.Action(ctx, req)
		if err != nil {
			t.Fatal(req.Action, err)
		}
		return data
	}
	action(b, Request{Action: "add_device", DeviceID: a.device})
	action(a, Request{Action: "add_device", DeviceID: b.device})
	if err = a.rest(ctx, "PATCH", "config/devices/"+b.device, map[string][]string{"addresses": {"tcp://" + dest}}, nil); err != nil {
		t.Fatal(err)
	}
	waitForPeer(t, "explicit proxy TCP connection", func() bool {
		s := a.Snapshot(ctx)
		return count.Load() > 0 && s.OnlineDeviceCount != nil && *s.OnlineDeviceCount == 2
	})
	src, dst := t.TempDir(), t.TempDir()
	id := action(a, Request{Action: "add_space", Path: src}).(AddSpaceResult).SpaceID
	action(a, Request{Action: "share_space", ID: id, DeviceID: b.device})
	waitForPeer(t, "invitation through proxy", func() bool { return len(b.Snapshot(ctx).Invitations) == 1 })
	action(b, Request{Action: "accept_space", ID: id, DeviceID: a.device, Path: dst})
	start := count.Load()
	payload := make([]byte, 1<<20)
	if _, err = rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(src, "sample.bin"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	action(a, Request{Action: "scan", ID: id})
	waitForPeer(t, "file received over proxy", func() bool {
		data, err := os.ReadFile(filepath.Join(dst, "sample.bin"))
		return err == nil && bytes.Equal(data, payload)
	})
	evidence := action(a, Request{Action: "inspect_exit", DeviceID: b.device}).(ExitObservation)
	if evidence.Exit != "explicit-proxy" || !evidence.ProxyTCP || evidence.ExplicitProxy != proxy || evidence.PID != a.cmd.Process.Pid || count.Load()-start < int64(len(payload)) {
		t.Fatalf("exit=%q proxyMatched=%v tcpMatched=%v bytes=%d", evidence.Exit, evidence.ProxyTCP, evidence.TCP, count.Load()-start)
	}
	t.Logf("1 MiB verified SHA256 %x; proxy bytes %d, engine PID and TCP socket matched", sha256.Sum256(payload), count.Load()-start)
}
