//go:build synccat_integration

package syncthing_test

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	st "synccat/agent/internal/syncthing"
)

// One receiver with a single concurrent pull slot and a fixed receive cap.
// Feed new blocks on every pass to avoid cross-folder block reuse.
func TestPriorityCompetition(t *testing.T) {
	st.OptInSync(t)
	a, b := st.NewLoopbackPeer(t, false), st.NewLoopbackPeer(t, false)
	st.PairLoopback(t, a, b)
	bulkMiB, rate := 16, 2048
	switch os.Getenv("SYNCCAT_PRIORITY_LOAD") {
	case "long":
		bulkMiB, rate = 64, 4096
	case "large":
		bulkMiB, rate = 128, 4096
	}
	b.Rest(t, "PATCH", "config/options", map[string]any{"maxFolderConcurrency": 1, "limitBandwidthInLan": true, "maxRecvKbps": rate}, nil)
	type folder struct{ id, src, dst string }
	add := func(label string) folder {
		src, dst := filepath.Join(a.Files, label), filepath.Join(b.Files, label)
		check(t, os.Mkdir(src, 0700))
		check(t, os.Mkdir(dst, 0700))
		id := a.Do(t, st.Request{Action: "add_space", Path: src}).(st.AddSpaceResult).SpaceID
		a.Do(t, st.Request{Action: "share_space", ID: id, DeviceID: b.ID})
		st.AwaitLoopback(t, "invitation", 30*time.Second, 150*time.Millisecond, func() bool {
			return slices.ContainsFunc(b.Snapshot(t.Context()).Invitations, func(v st.Invitation) bool { return v.FolderID == id })
		})
		b.Do(t, st.Request{Action: "accept_space", ID: id, DeviceID: a.ID, Path: dst})
		return folder{id, src, dst}
	}
	bulk, note := add("bulk"), add("notes")
	many := os.Getenv("SYNCCAT_PRIORITY_LOAD") == "files"
	pause := os.Getenv("SYNCCAT_PRIORITY_TEST") == "pause"
	toggle := func(enable, roundAuto bool) {
		if pause {
			b.Rest(t, "PATCH", "config/folders/"+bulk.id, map[string]bool{"paused": enable}, nil)
		} else {
			kind := "priority_begin"
			if !enable {
				if roundAuto {
					st.AwaitLoopback(t, "automatic release", 10*time.Second, 100*time.Millisecond, func() bool {
						check(t, b.MaintainPriority(t.Context()))
						var opt struct{ MaxFolderConcurrency int }
						b.Rest(t, "GET", "config/options", nil, &opt)
						return opt.MaxFolderConcurrency == 1
					})
					return
				}
				kind = "priority_cancel"
			}
			b.Do(t, st.Request{Action: "native", Native: &st.NativeRequest{Kind: kind, Space: note.id}})
			var opt struct{ MaxFolderConcurrency int }
			b.Rest(t, "GET", "config/options", nil, &opt)
			if (enable && opt.MaxFolderConcurrency != 2) || (!enable && opt.MaxFolderConcurrency != 1) {
				t.Fatal("concurrency mismatch")
			}
		}
	}
	for round := range 6 {
		priority := round%2 == 1
		rng := rand.New(rand.NewSource(int64(round + 1)))
		filename := fmt.Sprintf("change-%d.bin", round)
		stage := func(f folder, n int) [32]byte {
			data := make([]byte, n)
			_, err := rng.Read(data)
			check(t, err)
			if many && f == bulk {
				for part := range 512 {
					check(t, os.WriteFile(filepath.Join(f.src, fmt.Sprintf("%s-%03d", filename, part)), data[part<<15:(part+1)<<15], 0600))
				}
			} else {
				check(t, os.WriteFile(filepath.Join(f.src, filename), data, 0600))
			}
			a.Rest(t, "POST", "db/scan?folder="+f.id, nil, nil)
			return sha256.Sum256(data)
		}
		verified := func(f folder, want [32]byte) bool {
			if many && f == bulk {
				if stats(t, b, f.id).LocalFiles != (round+1)*512 {
					return false
				}
				h := sha256.New()
				for part := range 512 {
					block, err := os.ReadFile(filepath.Join(f.dst, fmt.Sprintf("%s-%03d", filename, part)))
					if err != nil {
						return false
					}
					h.Write(block)
				}
				if [32]byte(h.Sum(nil)) != want {
					t.Fatal("bulk hash mismatch")
				}
				return true
			}
			data, err := os.ReadFile(filepath.Join(f.dst, filename))
			if err != nil {
				return false
			}
			sum := sha256.Sum256(data)
			if sum != want {
				t.Fatal("hash mismatch")
			}
			return true
		}
		started := time.Now()
		bulkHash := stage(bulk, bulkMiB<<20)
		st.AwaitLoopback(t, "bulk active", 30*time.Second, 80*time.Millisecond, func() bool {
			s := stats(t, b, bulk.id)
			return s.State == "syncing" && s.NeedTotalItems > 0
		})
		start := time.Now()
		noteHash := stage(note, 128<<10)
		st.AwaitLoopback(t, "priority pending", 30*time.Second, 50*time.Millisecond, func() bool { return stats(t, b, note.id).NeedTotalItems > 0 })
		held := time.Now()
		if priority {
			toggle(true, false)
		}
		st.AwaitLoopback(t, "note completion", 40*time.Second, 50*time.Millisecond, func() bool { return verified(note, noteHash) })
		latency := time.Since(start)
		var hold time.Duration
		if priority {
			toggle(false, round != 1)
			hold = time.Since(held)
		}
		st.AwaitLoopback(t, "bulk completion", 60*time.Second, 100*time.Millisecond, func() bool { return verified(bulk, bulkHash) })
		elapsed := time.Since(started)
		t.Logf("round=%d priority=%t note=%v pendingAfter=%v held=%v total=%v MiB/s=%.2f hashes=ok", round+1, priority, latency, held.Sub(start), hold, elapsed, (float64(bulkMiB)+0.125)/elapsed.Seconds())
	}
}
