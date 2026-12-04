package observe

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficAcrossParallelPathsAndCounterBoundaries(t *testing.T) {
	at := time.Now()
	var tracker Tracker
	reading := Reading{Engine: at, Links: []Link{
		{Device: "peer", Key: "a", Channel: "tailnet", Path: "direct", In: 100},
		{Device: "peer", Key: "b", Channel: "native", Path: "quic", In: 500},
	}}
	tracker.update(at, reading, 15*time.Second)
	reading.Links[0].Path, reading.Links[0].In = "derp", 120
	reading.Links[1].In = 580
	records, paths := tracker.update(at.Add(5*time.Second), reading, 15*time.Second)
	if len(records) != 3 || records[0].Kind != "path_changed" || records[1].Path != "unknown" ||
		records[1].Channel != "tailnet" || records[1].In != 20 || records[2].Path != "quic" || records[2].In != 80 || paths[0].Path != "derp" {
		t.Fatalf("parallel traffic or path transition was misattributed: %+v, %+v", records, paths)
	}
	reading.Links[0].In = 4
	records, _ = tracker.update(at.Add(10*time.Second), reading, 15*time.Second)
	if len(records) != 1 || records[0].Reason != "counter_reset" {
		t.Fatalf("counter reset was not isolated: %+v", records)
	}
	reading.Links[0].In = 4_000
	records, _ = tracker.update(at.Add(time.Minute), reading, 15*time.Second)
	if len(records) != 3 || records[0].Reason != "sample_boundary" || records[1].In != 0 || records[2].In != 0 {
		t.Fatalf("traffic was carried over a sampling gap: %+v", records)
	}
}

func TestDeviceCountersKeepUnattributedTrafficWithoutDoubleCounting(t *testing.T) {
	at := time.Now()
	var tracker Tracker
	reading := Reading{Engine: at, Links: []Link{{Device: "peer", Key: "a", Channel: "native", Path: "tcp", In: 100}},
		Totals: map[string]Counters{"peer": {In: 100}}}
	tracker.update(at, reading, 15*time.Second)
	reading.Totals = map[string]Counters{"peer": {In: 900}}
	reading.Links[0].In = 700
	records, _ := tracker.update(at.Add(5*time.Second), reading, 15*time.Second)
	if len(records) != 2 || records[0].In != 600 || records[0].Path != "tcp" || records[1].In != 200 || records[1].Path != "unknown" {
		t.Fatalf("device traffic was lost or counted twice: %+v", records)
	}
	reading.Totals = map[string]Counters{"peer": {In: 950}}
	reading.Links = nil
	records, _ = tracker.update(at.Add(10*time.Second), reading, 15*time.Second)
	if len(records) != 2 || records[1].In != 50 || records[1].Channel != "unknown" {
		t.Fatalf("device counter did not preserve unattributed traffic across reconnect: %+v", records)
	}
}

func TestHistoryPaginationAliasAndRetention(t *testing.T) {
	root := t.TempDir()
	disk := store{root: root}
	now := time.Now().Truncate(time.Second)
	old := now.Add(-8 * 24 * time.Hour)
	if err := disk.append("regular", []Record{{At: old.UnixMilli(), Kind: "connected", Device: "test-device-id"}}, old); err != nil {
		t.Fatal(err)
	}
	var batch []Record
	for i := range 113 {
		batch = append(batch, Record{At: now.Add(time.Duration(i) * time.Millisecond).UnixMilli(), Kind: "traffic", Device: "test-device-id", In: 1})
	}
	if err := disk.append("regular", batch, now); err != nil {
		t.Fatal(err)
	}
	files, err := segments(filepath.Join(root, "regular"))
	if err != nil || len(files) != 1 {
		t.Fatalf("age limit did not remove the old segment: %+v, %v", files, err)
	}
	raw, err := os.ReadFile(files[0].path)
	if err != nil || bytes.Contains(raw, []byte("test-device-id")) {
		t.Fatalf("raw identifier was persisted or segment unreadable: %v", err)
	}
	// Reopen the store to exercise stable local aliases.
	reopened := store{root: root}
	query := Query{Mode: "regular", Device: "test-device-id", To: now.Add(time.Second).UnixMilli()}
	first, err := reopened.query(query, now)
	if err != nil || len(first.Records) != 100 || first.Next == nil || first.Records[0].At != batch[112].At {
		t.Fatalf("bad initial history page: %d records, %v", len(first.Records), err)
	}
	query.Cursor = first.Next
	last, err := reopened.query(query, now)
	if err != nil || len(last.Records) != 13 || last.Next != nil || last.Records[0].At != batch[12].At || last.Records[0].Device != first.Records[0].Device {
		t.Fatalf("history pages overlapped or alias changed: %d records, %v", len(last.Records), err)
	}
	remaining, err := prune(files, retention{time.Hour, 1}, now, 0)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("size limit failed to evict a segment: %v", err)
	}
}

func TestDiagnosticExpiryAndAllowlistedEvents(t *testing.T) {
	service := New(t.TempDir(), false)
	now := time.Now()
	if service.Status(now).Session != nil {
		t.Fatal("diagnostic session starts enabled")
	}
	if _, err := service.Start(now, "device"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(now, "other-device"); err == nil {
		t.Fatal("accepted a competing session")
	}
	service.Route(now, "other-device", "tailnet", true, false)
	service.Route(now, "device", "tcp://private.example:22000", true, true)
	service.Bridge(now, "device", true)
	if service.Status(now.Add(15*time.Minute)).Session != nil {
		t.Fatal("session remained active after expiry")
	}
	service.Close()
	page, err := service.Query(Query{Mode: "diagnostic", Device: "device", To: now.Add(time.Hour).UnixMilli()})
	if err != nil || len(page.Records) != 4 || page.Records[0].Reason != "expired" || page.Records[2].Channel != "unknown" ||
		page.Records[1].Kind != "bridge_opened" || page.Records[0].Device == "device" {
		t.Fatalf("unexpected diagnostic evidence: %+v, %v", page.Records, err)
	}
}

func TestStorageFailurePreservesLivePathAndReportsRecovery(t *testing.T) {
	service := New(t.TempDir(), false)
	defer service.Close()
	if err := os.MkdirAll(service.disk.root, 0700); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(service.disk.root, "regular")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	source := func() Source {
		return Source{Read: func(context.Context) (Reading, error) {
			return Reading{Engine: now, Links: []Link{{Device: "a", Key: "tcp", Channel: "native", Path: "tcp"}}}, nil
		}}
	}
	service.Tick(context.Background(), now, source)
	service.worker.Wait()
	if view := service.Status(now); !view.WriteGap || len(view.Paths) != 1 || view.Paths[0].Path != "tcp" {
		t.Fatalf("storage error affected the live observation: %+v", view)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	service.Tick(context.Background(), now.Add(regularInterval), source)
	service.worker.Wait()
	if service.Status(now).WriteGap {
		t.Fatal("storage warning remained after recovery")
	}
	page, err := service.Query(Query{Mode: "regular", To: now.Add(time.Minute).UnixMilli()})
	if err != nil || len(page.Records) == 0 || page.Records[0].Reason != "storage_unavailable" {
		t.Fatalf("storage recovery lacked a historical gap: %+v, %v", page, err)
	}
}
