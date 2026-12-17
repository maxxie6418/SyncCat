package observe

import (
	"bytes"
	"context"
	"errors"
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

func TestDiagnosticGapReasonsAndRecovery(t *testing.T) {
	s := New(t.TempDir(), false)
	defer s.Close()
	now := time.Now()
	status, err := s.Start(now, "peer")
	if err != nil {
		t.Fatal(err)
	}
	var in int64
	sample := func(failure error) {
		in += 100
		s.sample(t.Context(), Source{Read: func(context.Context) (Reading, error) {
			return Reading{Engine: now, Links: []Link{{Device: "peer", Key: "one", In: in}}}, failure
		}}, time.Second, status.Session)
	}
	sample(nil)
	reasons := []struct {
		err  error
		code string
	}{
		{errors.New("private.example.invalid"), "source_unavailable"},
		{context.DeadlineExceeded, "source_timeout"},
		{ErrUnverified, "engine_unverified"},
		{ErrEngineStopped, "engine_stopped"},
		{ErrReadRejected, "source_rejected"},
		{ErrInvalidReading, "source_incomplete"},
	}
	for _, reason := range reasons {
		sample(reason.err)
		sample(reason.err)
		view := s.Status(time.Now())
		if view.Gap != reason.code || len(view.Paths) != 0 {
			t.Fatalf("unexpected live gap %q", view.Gap)
		}
	}
	sample(nil)
	if s.Status(time.Now()).Gap != "" {
		t.Fatal("gap not cleared after recovery")
	}
	for _, mode := range []string{"diagnostic", "regular"} {
		page, err := s.Query(Query{Mode: mode, Device: "peer", To: time.Now().UnixMilli()})
		if err != nil {
			t.Fatal(err)
		}
		gaps, resumed := 0, 0
		for _, record := range page.Records {
			switch record.Kind {
			case "gap":
				if gaps >= len(reasons) || record.Reason != reasons[len(reasons)-1-gaps].code {
					t.Fatalf("%s unexpected or unredacted reason %q", mode, record.Reason)
				}
				gaps++
			case "resumed":
				resumed++
			case "traffic":
				t.Fatalf("%s counted traffic across a failed read", mode)
			}
		}
		if gaps != len(reasons) || resumed != 1 {
			t.Fatalf("%s: %d gaps, %d recoveries", mode, gaps, resumed)
		}
	}
}

func TestImmediateDiagnosticReadBeforeNextTick(t *testing.T) {
	for _, reason := range []string{"manual", "expired"} {
		t.Run(reason, func(t *testing.T) {
			service := New(t.TempDir(), false)
			defer service.Close()
			now := time.Now()
			if _, err := service.Start(now, "private-device-id"); err != nil {
				t.Fatal(err)
			}
			end := now.Add(15 * time.Minute)
			if reason == "manual" {
				end = now.Add(time.Millisecond)
				service.Stop(end)
			} else {
				service.Status(end)
			}
			query := Query{Mode: "diagnostic", Device: "private-device-id", From: now.UnixMilli(), To: end.UnixMilli()}
			for range 2 {
				page, err := service.Query(query)
				if err != nil || len(page.Records) != 2 || page.Records[0].Kind != "diagnostic_ended" ||
					page.Records[0].Reason != reason || page.Records[1].Kind != "diagnostic_started" ||
					page.Records[1].Device == query.Device || page.WriteGap {
					t.Fatalf("unexpected immediate query: %+v, %v", page, err)
				}
			}
		})
	}
}

func TestDiagnosticReadDuringSample(t *testing.T) {
	service := New(t.TempDir(), false)
	defer service.Close()
	now := time.Now()
	if _, err := service.Start(now, "peer"); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	service.Tick(context.Background(), now, func() Source {
		return Source{
			Read: func(context.Context) (Reading, error) { return Reading{Engine: now}, nil },
			Events: func(ctx context.Context, _ int) ([]EngineEvent, error) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return nil, nil
			},
		}
	})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("sampler did not read events")
	}
	service.Stop(time.Now())
	query := Query{Mode: "diagnostic", Device: "peer", To: time.Now().UnixMilli()}
	const readers = 6
	results := make(chan bool, readers)
	for range readers {
		go func() {
			page, err := service.Query(query)
			counts := map[string]int{}
			for _, row := range page.Records {
				counts[row.Kind]++
			}
			results <- err == nil && !page.WriteGap && counts["diagnostic_started"] == 1 && counts["diagnostic_ended"] == 1
		}()
	}
	close(release)
	for range readers {
		if !<-results {
			t.Fatal("concurrent read lost or duplicated a session boundary")
		}
	}
}

func TestImmediateDiagnosticWriteFailureIsVisible(t *testing.T) {
	service := New(t.TempDir(), false)
	defer service.Close()
	if err := os.MkdirAll(service.disk.root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(service.disk.root, "diagnostic"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := service.Start(now, "peer"); err != nil {
		t.Fatal(err)
	}
	service.Stop(now)
	page, _ := service.Query(Query{Mode: "diagnostic", To: now.UnixMilli()})
	if !page.WriteGap || !service.Status(now).WriteGap {
		t.Fatal("failed flush did not flag the storage gap")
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

func TestResourceHistoryRejectsGapsResetsAndExpiredData(t *testing.T) {
	var history resourceHistory
	start := time.Unix(1800000000, 0)
	engine := start
	add := func(minute int, cpu, read uint64) *ResourceTrend {
		return history.add(start.Add(time.Duration(minute)*time.Minute), engine, &Usage{CPUMillis: &cpu, ReadBytes: &read})
	}
	add(0, 0, 10)
	if history.due(start.Add(59 * time.Second)) {
		t.Fatal("sampled more than once per minute")
	}
	first := add(1, 6000, 6010)
	if first.Mean.Seconds != 60 || *first.Mean.CPU != 10 || *first.Mean.Read != 100 || first.Mean.Write != nil || first.Hours[23].CPU == nil {
		t.Fatalf("bad mean %+v", first.Mean)
	}
	add(4, 9000, 8000)
	engine = start.Add(time.Minute)
	add(5, 50000, 22000)
	after := add(6, 51000, 10)
	if after.Mean.Seconds != 120 || *after.Mean.Read != 100 || *first.Mean.CPU != 10 {
		t.Fatal("gap, restart or counter reset contaminated the average")
	}
	expired := add(1500, 53000, 3000)
	if expired.Mean.Seconds != 0 || expired.Mean.CPU != nil || len(history.samples) != 1 {
		t.Fatal("expired samples retained")
	}
}

func TestRegularShortConnections(t *testing.T) {
	s := New(t.TempDir(), false)
	defer s.Close()
	now := time.Now()
	engine := now.Add(-10 * time.Second)
	src := Source{
		Read: func(context.Context) (Reading, error) { return Reading{Engine: engine}, nil },
		Events: func(_ context.Context, after int) ([]EngineEvent, error) {
			if after == 3 {
				return nil, nil
			}
			return []EngineEvent{{1, now.Add(-2 * time.Second), "A", true}, {2, now.Add(-time.Second), "A", false}, {3, now, "B", true}}, nil
		},
	}
	s.sample(t.Context(), src, regularInterval, nil)
	// Model consecutive regular ticks. Two synchronous calls can share the
	// same millisecond, which correctly produces a sample_boundary gap.
	s.tracker.at = s.tracker.at.Add(-regularInterval)
	s.sample(t.Context(), src, regularInterval, nil)
	s.ConnectionAction("A", "device_connect", "native", false)
	page, err := s.Query(Query{Mode: "regular", Device: "A", To: time.Now().UnixMilli()})
	if err != nil || len(page.Records) != 3 || page.Records[0].Channel != "native" || page.Records[0].Kind != "connect_requested" || page.Records[1].Kind != "engine_disconnected" || page.Records[2].Kind != "engine_connected" {
		t.Fatalf("unexpected history: %+v %v", page, err)
	}
}
