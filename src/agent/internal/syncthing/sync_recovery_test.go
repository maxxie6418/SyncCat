//go:build synccat_integration

package syncthing_test

import (
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	st "synccat/agent/internal/syncthing"
)

// Only A has a dialable address. Drop established sockets and reject new
// connections without telling either engine to pause or modify its profile.
func interruptiblePair(t *testing.T, a, b st.LoopbackPeer) func(bool) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	var mu sync.Mutex
	online := true
	active := map[net.Conn]bool{}
	set := func(on bool) {
		mu.Lock()
		defer mu.Unlock()
		online = on
		if !on {
			for conn := range active {
				_ = conn.Close()
			}
		}
	}
	var wg sync.WaitGroup
	t.Cleanup(func() { listener.Close(); set(false); wg.Wait() })
	wg.Go(func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if !online {
				mu.Unlock()
				in.Close()
				continue
			}
			active[in] = true
			mu.Unlock()
			wg.Go(func() {
				defer func() {
					mu.Lock()
					delete(active, in)
					mu.Unlock()
					in.Close()
				}()
				out, err := net.DialTimeout("tcp4", strings.TrimPrefix(b.Address, "tcp://"), time.Second)
				if err != nil {
					return
				}
				defer out.Close()
				wg.Go(func() { io.Copy(in, out); in.Close() })
				io.Copy(out, in)
			})
		}
	})
	b.Do(t, st.Request{Action: "add_device", DeviceID: a.ID})
	peer := b
	peer.Address = "tcp://" + listener.Addr().String()
	a.Pair(t, peer)
	st.AwaitLoopback(t, "TCP through test socket", 30*time.Second, 100*time.Millisecond, func() bool {
		c := a.Connection(t, b.ID)
		return c.Connected && c.Address == listener.Addr().String() && b.Connection(t, a.ID).Connected
	})
	return set
}

func TestLoopbackRecovery(t *testing.T) {
	st.OptInSync(t)
	a, b := st.NewLoopbackPeer(t, false), st.NewLoopbackPeer(t, false)
	link := interruptiblePair(t, a, b)
	id := a.Do(t, st.Request{Action: "add_space", Path: a.Files}).(st.AddSpaceResult).SpaceID
	dst := st.OfferLoopback(t, a, b, id)
	b.Do(t, st.Request{Action: "accept_space", ID: id, Path: dst, DeviceID: a.ID})
	ctx := t.Context()
	for _, p := range []st.LoopbackPeer{a, b} {
		p.Do(t, st.Request{Action: "set_scan_options", ID: id, Watcher: new(false), ScanEvery: new(3600)})
	}
	wait := func(what string, f func() bool) {
		t.Helper()
		st.AwaitLoopback(t, what, 75*time.Second, 100*time.Millisecond, f)
	}
	caught := func(p st.LoopbackPeer) bool {
		snap := p.Snapshot(ctx)
		if len(snap.Spaces) != 1 || len(snap.Spaces[0].Peers) != 1 || snap.Spaces[0].State != "idle" {
			return false
		}
		s := snap.Spaces[0].Peers[0]
		return !s.Stale && s.State == "valid" && s.Completion != nil && *s.Completion == 100 && s.NeedItems != nil && *s.NeedItems == 0 && s.NeedDeletes != nil && *s.NeedDeletes == 0
	}
	cut := func() {
		link(false)
		wait("both engines disconnected", func() bool {
			return !a.Connection(t, b.ID).Connected && !b.Connection(t, a.ID).Connected
		})
		if caught(a) || caught(b) {
			t.Fatal("disconnected peer shown as current")
		}
	}
	trace := func(phase string, want digest) {
		t.Helper()
		start := time.Now()
		link(true)
		// Only count effective file progress, not TLS handshakes and index traffic.
		wait(phase+" first file bytes", func() bool {
			s := stats(t, b, id)
			c := b.Connection(t, a.ID)
			return c.Connected && c.InBytes >= 128<<10 && s.GlobalFiles == want.Files &&
				(s.LocalBytes == want.Bytes || s.NeedBytes > 0 && s.NeedBytes < want.Bytes-s.LocalBytes)
		})
		first := time.Since(start)
		wait(phase+" complete and empty queues", func() bool {
			if !stats(t, b, id).complete(want) || !caught(a) || !caught(b) {
				return false
			}
			for _, p := range []st.LoopbackPeer{a, b} {
				q, err := p.QueueWithProgress(ctx, nil, true)
				if err != nil || q.Partial || len(q.Items) > 0 {
					return false
				}
			}
			return true
		})
		elapsed := time.Since(start)
		got := hashSample(t, dst)
		if got != want {
			t.Fatalf("%s digest %+v, want %+v", phase, got, want)
		}
		t.Logf("%s first=%.3f completed=%.3f bytes=%d wire=%d emptyQueues=true data=%s tree=%s", phase, first.Seconds(), elapsed.Seconds(), got.Bytes, b.Connection(t, a.ID).InBytes, got.Data, got.Tree)
	}
	scan := func(p st.LoopbackPeer) { p.Rest(t, "POST", "db/scan?folder="+id, nil, nil) }
	random := rand.New(rand.NewSource(479))
	put := func(name string, n int64) {
		f, err := os.Create(filepath.Join(a.Files, name))
		check(t, err)
		_, err = io.CopyN(f, random, n)
		check(t, f.Close())
		check(t, err)
	}
	wait("initial index", func() bool { return caught(a) && caught(b) })
	put("large.bin", 128<<20)
	a.Do(t, st.Request{Action: "scan", ID: id})
	st.AwaitLoopback(t, "live scan", 3*time.Second, 5*time.Millisecond, func() bool { return stats(t, a, id).State == "scanning" })
	cut()
	want := hashSample(t, a.Files)
	wait("sender indexed offline", func() bool { return stats(t, a, id).complete(want) })
	trace("scan-cut", want)

	path := filepath.Join(a.Files, "large.bin")
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	check(t, err)
	block := make([]byte, 128<<10)
	_, err = random.Read(block)
	check(t, err)
	_, err = f.WriteAt(block, 64<<20)
	check(t, f.Close())
	check(t, err)
	before := a.Connection(t, b.ID)
	started := time.Now()
	scan(a)
	want = hashSample(t, a.Files)
	wait("partial update", func() bool {
		s, err := os.Stat(filepath.Join(dst, "large.bin"))
		if err != nil {
			return false
		}
		src, err := os.Stat(path)
		return err == nil && s.ModTime().Equal(src.ModTime()) && caught(a) && caught(b)
	})
	elapsed := time.Since(started)
	after := a.Connection(t, b.ID)
	wire := after.OutBytes - before.OutBytes
	if hashSample(t, dst) != want || before.StartedAt != after.StartedAt || wire < int64(len(block)) || wire >= want.Bytes {
		t.Fatal("partial edit did not reuse unchanged blocks")
	}
	t.Logf("partial bytes=%d wire=%d completed=%.3f data=%s", len(block), wire, elapsed.Seconds(), want.Data)

	_, err = a.TransferLimits(ctx, "", &st.RateLimits{Upload: 2048})
	check(t, err)
	put("in-flight.bin", 16<<20)
	scan(a)
	wait("transfer active", func() bool {
		s := stats(t, b, id)
		return s.NeedBytes > 0 && s.NeedBytes < 15<<20
	})
	cut()
	b.Restart(t)
	_, err = a.TransferLimits(ctx, "", &st.RateLimits{})
	check(t, err)
	trace("transfer-cut-restart", hashSample(t, a.Files))

	cut()
	check(t, os.Remove(filepath.Join(a.Files, "in-flight.bin")))
	check(t, os.WriteFile(path, []byte("A revised the shared file"), 0600))
	check(t, os.WriteFile(filepath.Join(dst, "large.bin"), []byte("B independently revised its own copy"), 0600))
	scan(a)
	scan(b)
	start := time.Now()
	link(true)
	var conflict string
	wait("conflicting revisions and deletion converged", func() bool {
		entries, err := os.ReadDir(a.Files)
		check(t, err)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "large.sync-conflict-") {
				conflict = e.Name()
			}
		}
		if conflict == "" || !caught(a) || !caught(b) {
			return false
		}
		for _, dir := range []string{a.Files, dst} {
			if _, err := os.Stat(filepath.Join(dir, "in-flight.bin")); !os.IsNotExist(err) {
				return false
			}
			x, err := os.ReadFile(filepath.Join(dir, "large.bin"))
			if err != nil {
				return false
			}
			y, err := os.ReadFile(filepath.Join(dir, conflict))
			if err != nil {
				return false
			}
			both := []string{string(x), string(y)}
			if !slices.Contains(both, "A revised the shared file") || !slices.Contains(both, "B independently revised its own copy") {
				return false
			}
		}
		return true
	})
	got := hashSample(t, dst)
	if got != hashSample(t, a.Files) || got.Files != 2 {
		t.Fatal("offline revisions differ")
	}
	t.Logf("idle-cut completed=%.3f delete=true conflicts=1 data=%s tree=%s", time.Since(start).Seconds(), got.Data, got.Tree)

	cut()
	a.Do(t, st.Request{Action: "stop_sharing", ID: id, DeviceID: b.ID})
	put("private.bin", 1<<20)
	scan(a)
	link(true)
	wait("pair reconnects after share revoked", func() bool { return a.Connection(t, b.ID).Connected && b.Connection(t, a.ID).Connected })
	st.AwaitLoopback(t, "revocation reflected on peer", 30*time.Second, 100*time.Millisecond, func() bool {
		s := b.Snapshot(ctx)
		return len(s.Spaces) == 1 && len(s.Spaces[0].Peers) == 1 && s.Spaces[0].Peers[0].State == "notSharing" && !s.Spaces[0].Peers[0].Stale
	})
	if hashSample(t, dst) != got {
		t.Fatal("withdrawn share changed after reconnect")
	}
	t.Logf("revoked share preserved tree=%s", got.Tree)
}
