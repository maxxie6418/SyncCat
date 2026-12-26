//go:build synccat_integration

package syncthing_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/observe"
	st "synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
	"synccat/agent/internal/webadmin"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Same distribution as TP05. This seed defines a reproducible replacement
// for the random content and hierarchy that were not kept in the repository.
func sample(t *testing.T, path string) {
	const small, medium, large = 20463, 8998, 328
	const rest = 1<<30 - small*4096 - medium*65536
	dirs := make([]string, 9911)
	for i := range dirs {
		parent := path
		if i >= 100 {
			parent = dirs[i%100]
		}
		dirs[i] = filepath.Join(parent, fmt.Sprintf("dir-%05d", i))
		check(t, os.Mkdir(dirs[i], 0700))
	}
	sizes := make([]int, small+medium+large)
	for i := range sizes {
		switch {
		case i < small:
			sizes[i] = 4096
		case i < small+medium:
			sizes[i] = 65536
		default:
			sizes[i] = rest / large
			if i-small-medium < rest%large {
				sizes[i]++
			}
		}
	}
	rng := rand.New(rand.NewSource(20261226))
	rng.Shuffle(len(sizes), func(i, j int) { sizes[i], sizes[j] = sizes[j], sizes[i] })
	buf := make([]byte, slices.Max(sizes))
	for i, n := range sizes {
		_, err := rng.Read(buf[:n])
		check(t, err)
		check(t, os.WriteFile(filepath.Join(dirs[i%len(dirs)], fmt.Sprintf("%05d.bin", i)), buf[:n], 0600))
	}
}

type digest struct {
	Files, Dirs int
	Bytes       int64
	Data, Tree  string
}

func hashSample(t *testing.T, root string) digest {
	t.Helper()
	var d digest
	data, tree := sha256.New(), sha256.New()
	buf := make([]byte, 128<<10)
	check(t, fs.WalkDir(os.DirFS(root), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if entry.IsDir() {
			if path == ".stfolder" || path == ".syncCat" {
				return fs.SkipDir
			}
			d.Dirs++
			fmt.Fprintf(tree, "d %s\n", path)
			return nil
		}
		if path == ".stignore" {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected sample entry %s", path)
		}
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		h := sha256.New()
		n, err := io.CopyBuffer(io.MultiWriter(data, h), f, buf)
		f.Close()
		if err != nil {
			return err
		}
		d.Bytes += n
		d.Files++
		fmt.Fprintf(tree, "f %s %d %x\n", path, n, h.Sum(nil))
		return nil
	}))
	d.Data, d.Tree = fmt.Sprintf("%x", data.Sum(nil)), fmt.Sprintf("%x", tree.Sum(nil))
	return d
}

// Use real Go background tasks and HTTP handlers but no container, external
// listener, user profile, Tailnet credentials or enabled backup jobs.
func receiverServices(t *testing.T, b st.LoopbackPeer) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	network := tailnet.New(b.State)
	t.Cleanup(network.Close)
	ob := observe.New(b.State, false)
	t.Cleanup(ob.Close)
	network.ObserveBridgeChanges(ob.Bridge)
	activity, err := webadmin.OpenActivity(b.State)
	check(t, err)
	t.Cleanup(func() { activity.Close() })
	c := &webadmin.Console{Manager: b.Manager, State: b.State, Gate: make(chan struct{}, 1), Tailnet: network, Activity: activity, Observation: ob}
	c.Backups, err = webadmin.NewBackups(ctx, c, t.TempDir(), t.TempDir())
	check(t, err)
	t.Cleanup(c.Backups.Close)
	assets := t.TempDir()
	check(t, os.WriteFile(filepath.Join(assets, "web.html"), []byte("isolated"), 0600))
	handler, err := webadmin.New(filepath.Join(b.State, "web-auth.json"), assets, "", "931680", nil, c)
	check(t, err)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "http://127.0.0.1/", nil))
	if response.Code != 200 {
		t.Fatalf("Web handler: %d", response.Code)
	}
	var wg sync.WaitGroup
	wg.Go(func() { c.RecordActivity(ctx) })
	wg.Go(c.Backups.Schedule)
	wg.Go(func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				ob.Tick(ctx, now, func() observe.Source {
					c.Gate <- struct{}{}
					defer func() { <-c.Gate }()
					return connectivity.CaptureObservation(c.Manager, network)
				})
			case <-ctx.Done():
				return
			}
		}
	})
	t.Cleanup(func() { cancel(); wg.Wait() })
}

type folderStats struct {
	State                                                             string
	LocalFiles, LocalDirectories, GlobalFiles, NeedTotalItems, Errors int
	LocalBytes, NeedBytes                                             int64
}

func stats(t *testing.T, p st.LoopbackPeer, id string) folderStats {
	t.Helper()
	var s folderStats
	p.Rest(t, "GET", "db/status?folder="+id, nil, &s)
	return s
}

func (s folderStats) complete(d digest) bool {
	return s.State == "idle" && s.LocalFiles == d.Files && s.LocalDirectories == d.Dirs && s.LocalBytes == d.Bytes && s.NeedTotalItems == 0 && s.NeedBytes == 0 && s.Errors == 0
}

func copiers(t *testing.T, b st.LoopbackPeer, path string, n int) int {
	t.Helper()
	if n >= 0 {
		b.Rest(t, "PATCH", path, map[string]int{"copiers": n}, nil)
	}
	var got struct {
		Copiers      *int
		DisableFsync *bool
	}
	b.Rest(t, "GET", path, nil, &got)
	if got.Copiers == nil || n >= 0 && *got.Copiers != n || got.DisableFsync == nil || *got.DisableFsync {
		t.Fatalf("unexpected copier or fsync setting at %s", path)
	}
	return *got.Copiers
}

func TestServiceSmallFiles(t *testing.T) {
	st.OptInSync(t)
	a := st.NewLoopbackPeer(t, false)
	sample(t, a.Files)
	want := hashSample(t, a.Files)
	t.Logf("source=%+v", want)
	if want.Files != 29789 || want.Dirs != 9911 || want.Bytes != 1<<30 {
		t.Fatal("unexpected sample")
	}
	started := time.Now()
	id := a.Do(t, st.Request{Action: "add_space", Path: a.Files}).(st.AddSpaceResult).SpaceID
	st.AwaitLoopback(t, "sender index", 5*time.Minute, 500*time.Millisecond, func() bool {
		s := stats(t, a, id)
		t.Logf("index %.3f %+v", time.Since(started).Seconds(), s)
		return s.complete(want)
	})
	for i := range 6 {
		if !t.Run(fmt.Sprintf("round-%d", i+1), func(t *testing.T) {
			b := st.NewLoopbackPeer(t, true)
			// A single dialer avoids an inbound/outbound race during pairing.
			b.Do(t, st.Request{Action: "add_device", DeviceID: a.ID})
			a.Pair(t, b)
			st.AwaitLoopback(t, "active authenticated connection", 45*time.Second, 100*time.Millisecond, func() bool {
				c := b.Connection(t, a.ID)
				return c.Connected && !c.StartedAt.IsZero() && c.InBytes > 0 && a.Connection(t, b.ID).Connected
			})
			dst := st.OfferLoopback(t, a, b, id)
			defer a.Do(t, st.Request{Action: "remove_device", DeviceID: b.ID})
			const defaults = "config/defaults/folder"
			baseline := copiers(t, b, defaults, -1)
			n := baseline
			if i%2 != 0 {
				n = copiers(t, b, defaults, 8)
			}
			c0 := b.Connection(t, a.ID)
			if !c0.Connected || c0.StartedAt.IsZero() || c0.InBytes <= 0 {
				t.Fatal("missing initial connection counters")
			}
			t.Logf("start pid=%d copiers=%d", b.Command.Process.Pid, n)
			var first, elapsed float64
			var wire int64
			var path string
			t.Cleanup(func() {
				b.Close()
				if t.Failed() {
					return
				}
				cpu := b.Command.ProcessState.UserTime() + b.Command.ProcessState.SystemTime()
				t.Logf("result copiers=%d path=%s first=%.3f elapsed=%.3f wire=%d MB/s=%.3f engineCPU=%.3f", n, path, first, elapsed, wire, float64(want.Bytes)/elapsed/1e6, cpu.Seconds())
			})
			start := time.Now()
			b.Do(t, st.Request{Action: "accept_space", Path: dst, ID: id, DeviceID: a.ID})
			if copiers(t, b, "config/folders/"+id, -1) != n {
				t.Fatal("folder did not inherit copier setting")
			}
			receiverServices(t, b)
			st.AwaitLoopback(t, "receiver completion", 10*time.Minute, 500*time.Millisecond, func() bool {
				s := stats(t, b, id)
				c := b.Connection(t, a.ID)
				if !c.Connected || c.Address != c0.Address || c.InBytes < c0.InBytes+wire {
					t.Fatalf("benchmark link changed: connected=%v sameEndpoint=%v inBytes=%d previous=%d", c.Connected, c.Address == c0.Address, c.InBytes, c0.InBytes+wire)
				}
				elapsed = time.Since(start).Seconds()
				path, wire = c.Type, c.InBytes-c0.InBytes
				if first == 0 && s.LocalFiles > 0 {
					first = elapsed
				}
				usage, _ := json.Marshal(observe.ProcessUsage(b.Command.Process.Pid))
				t.Logf("sample %.3f wire=%d usage=%s %+v", elapsed, wire, usage, s)
				return s.complete(want)
			})
			if got := hashSample(t, dst); got != want {
				t.Fatalf("receiver digest %+v, want %+v", got, want)
			}
			t.Logf("verified data=%s tree=%s", want.Data, want.Tree)
			if n != baseline {
				copiers(t, b, "config/folders/"+id, baseline)
				copiers(t, b, defaults, baseline)
			}
		}) {
			t.FailNow()
		}
	}
}
