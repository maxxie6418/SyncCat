package webadmin

import (
	"context"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestBatchRecovery(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	open := func() *Activity {
		a, err := OpenActivity(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Close() })
		return a
	}
	a := open()
	now := time.Now()
	at := now.Add(-time.Minute)
	event := func(device, state string, n int64) syncthing.ProgressEvent {
		at = at.Add(time.Second)
		return syncthing.ProgressEvent{Space: "photos", Device: device, At: at, State: state, CompletionData: syncthing.CompletionData{NeedItems: &n, NeedBytes: new(int64(4003695)), NeedDeletes: new(int64), Sequence: new(int64(50))}}
	}
	save := func(gap bool, events ...syncthing.ProgressEvent) {
		tx, err := a.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = saveProgress(ctx, tx, syncthing.ActivityBatch{Gap: gap, Progress: events}, now); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(device string) []SyncBatch {
		page, err := a.Query(ctx, ActivityQuery{Batches: "latest", Space: "photos", Device: device}, false)
		if err != nil {
			t.Fatal(err)
		}
		return page.Batches
	}
	save(false, event("B", "checking", 0))
	if len(read("")) != 0 {
		t.Fatal("invented a batch")
	}
	save(false, event("B", "pending", 33), event("B", "pending", 11), event("C", "pending", 8), event("B", "interrupted", 0))
	if b := read("B"); len(b) != 1 || b[0].State != "interrupted" || b[0].Remaining != 11 || b[0].Initial != 33 {
		t.Fatal(b)
	}
	a.Close()
	a = open()
	save(true, event("B", "checking", 0))
	seq := int64(50)
	verify := func(_ context.Context, s, d string) syncthing.ProgressEvent {
		if d != "B" {
			return event(d, "interrupted", 0)
		}
		e := event(d, "complete", 0)
		e.Sequence = &seq
		return e
	}
	a.checkBatches(ctx, syncthing.ActivityBatch{Check: verify})
	if got := read("B")[0]; got.State == "complete" {
		t.Fatal("old index", got)
	}
	if _, err := a.db.Exec("UPDATE sync_batches SET checked=? WHERE device='B'", time.Now().Add(-7*time.Second).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	hintBatch := syncthing.ActivityBatch{IndexHints: []syncthing.IndexHint{{Space: "other", Device: "B"}}, Check: func(ctx context.Context, space, device string) syncthing.ProgressEvent {
		calls++
		return verify(ctx, space, device)
	}}
	a.checkBatches(ctx, hintBatch)
	if calls != 0 {
		t.Fatal("unrelated index triggered check")
	}
	hintBatch.IndexHints[0].Space = "photos"
	a.checkBatches(ctx, hintBatch)
	a.checkBatches(ctx, hintBatch)
	if calls != 1 || read("B")[0].State == "complete" {
		t.Fatal("index hint bypassed limit or sequence check", calls)
	}
	seq++
	save(false, event("B", "checking", 0))
	a.checkBatches(ctx, syncthing.ActivityBatch{Check: verify})
	if got := read("B")[0]; got.State != "complete" || !got.Gap || got.Remaining != 0 {
		t.Fatal(got)
	}
	late := event("B", "pending", 1)
	late.At = at.Add(-time.Minute)
	save(false, late)
	if got := read("B")[0]; got.State != "complete" {
		t.Fatal("late duplicate reopened history")
	}
	save(false, event("B", "pending", 7))
	if got := read(""); len(got) != 2 || got[0].Initial != 7 {
		t.Fatal(got)
	}
	page, err := a.Query(ctx, ActivityQuery{Batches: "history", Device: "B", To: at.Add(-time.Millisecond).UnixMilli()}, false)
	if err != nil || len(page.Batches) != 1 || page.Batches[0].State != "complete" {
		t.Fatal(page, err)
	}
	if _, err = a.db.Exec("INSERT INTO space_access VALUES('photos','hidden')"); err != nil {
		t.Fatal(err)
	}
	if len(read("")) != 0 {
		t.Fatal("hidden space leaked")
	}
}

func TestBatchBounds(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	now := time.Now()
	_, err = a.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<5010)
 INSERT INTO sync_batches(space,device,state,initial,remaining,deletes,started,at) SELECT 's','d','complete',1,0,0,0,?+i FROM n`, now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	for i, expected := range []int{5000, 0} {
		tx, err := a.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = saveProgress(t.Context(), tx, syncthing.ActivityBatch{}, now.AddDate(0, 0, i*31)); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = tx.QueryRow("SELECT count(*) FROM sync_batches").Scan(&n); err != nil || n != expected {
			t.Fatal(n, err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}
