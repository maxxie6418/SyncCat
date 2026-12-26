//go:build synccat_integration

package connectivity

import (
	"io/fs"
	"os"
	"slices"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestProbeMemoryOnly(t *testing.T) {
	for _, path := range []string{"tailnet", "lan-tcp"} {
		a, b := probeConfigs(t, path, "both")
		a.MaxBytes, b.MaxBytes = probeBytes, probeBytes
		a.Duration, b.Duration = probeTime, probeTime
		got := probeTestRun(t, a, b, &probeTestSockets{})
		if got.Upload.Bytes != probeBytes || got.Download.Bytes != probeBytes {
			t.Fatal("wrong full-size transfer")
		}
	}
}

func TestProbeSlowStream(t *testing.T) {
	a, b := probeConfigs(t, "tailnet", "upload")
	a.MaxBytes, b.MaxBytes = probeBytes, probeBytes
	a.Duration, b.Duration = probeTime, probeTime
	start := time.Now()
	got := probeTestRun(t, a, b, &probeTestSockets{delay: 6 * time.Millisecond})
	if got.Upload.Bytes >= probeBytes || got.Upload.ElapsedMs != 10000 || time.Since(start) > probeTime+time.Second {
		t.Fatal("time cap failed", got.Upload)
	}
}

// Authenticate with the pinned engines' actual leaves, without exposing a
// public socket or adding probe traffic to either Syncthing folder.
func TestProbePairedEngines(t *testing.T) {
	syncthing.OptInSync(t)
	a, b := syncthing.NewLoopbackPeer(t, false), syncthing.NewLoopbackPeer(t, false)
	syncthing.PairLoopback(t, a, b)
	id := a.Do(t, syncthing.Request{Action: "add_space", Path: a.Files}).(syncthing.AddSpaceResult).SpaceID
	dst := syncthing.OfferLoopback(t, a, b, id)
	b.Do(t, syncthing.Request{Action: "accept_space", Path: dst, ID: id, DeviceID: a.ID})
	ctx := t.Context()
	names := func(root string) []string {
		var entries []string
		if err := fs.WalkDir(os.DirFS(root), ".", func(path string, _ fs.DirEntry, err error) error {
			entries = append(entries, path)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return entries
	}
	record := func(p syncthing.LoopbackPeer, root string) func() {
		read := p.CaptureActivity()
		generation, cursor, _, err := read(ctx, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		before := names(root)
		return func() {
			_, _, batch, err := read(ctx, generation, cursor)
			if err != nil || len(batch.Files) > 0 || !slices.Equal(before, names(root)) {
				t.Fatalf("probe changed a folder or its activity: %v", err)
			}
		}
	}
	verifyA, verifyB := record(a, a.Files), record(b, dst)
	one, err := a.IdentityCertificate()
	if err != nil {
		t.Fatal(err)
	}
	two, err := b.IdentityCertificate()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"tailnet", "lan-tcp"} {
		x, y := probeConfigs(t, path, "both")
		x.LocalID, x.PeerID, x.Certificate = a.ID, b.ID, one
		y.LocalID, y.PeerID, y.Certificate = b.ID, a.ID, two
		probeTestRun(t, x, y, &probeTestSockets{})
	}
	verifyA()
	verifyB()
}
