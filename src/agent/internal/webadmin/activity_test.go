package webadmin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestActivityPagesKeepBurstsGrouped(t *testing.T) {
	activity, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer activity.Close()
	ctx := t.Context()
	at := time.Now().Add(-time.Minute).UnixMilli()
	tx, err := activity.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	add := func(name string, at int64) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, `INSERT INTO activity(at,space,path,action,device) VALUES(?, 'space', ?, 'added', 'peer')`,
			at, name); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 198 {
		add(fmt.Sprintf("other%d/file.txt", i), at+1000)
	}
	// Two events precede the former raw page boundary and nineteen follow it.
	for i := range 21 {
		add(fmt.Sprintf("burst/event%d.txt", i), at-int64(i*10))
	}
	add("final/file.txt", at-1000)
	add("last/file.txt", at-2000)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, err := activity.Query(ctx, ActivityQuery{Group: true}, false)
	if err != nil || len(first.Items) != 220 || first.Next != 200 || first.Items[198].BatchTotal != 21 {
		t.Fatalf("first grouped page: rows=%d next=%d err=%v", len(first.Items), first.Next, err)
	}
	if first.Items[len(first.Items)-1].Path != "final/file.txt" {
		t.Fatalf("first page ends with %+v", first.Items[len(first.Items)-1])
	}
	last, err := activity.Query(ctx, ActivityQuery{Group: true, Offset: first.Next}, false)
	if err != nil || len(last.Items) != 1 || last.Items[0].Path != "last/file.txt" || last.Next != 0 {
		t.Fatalf("trailing group: %+v err=%v", last, err)
	}
	export, err := activity.Query(ctx, ActivityQuery{Group: true, Offset: first.Next}, true)
	if err != nil || len(export.Items) != 221 {
		t.Fatalf("filtered export has %d events: %v", len(export.Items), err)
	}
}

func TestActivityMigratesDeviceAndExportsOnlyMatchingRows(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(root, "web-activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err = legacy.Exec(`CREATE TABLE activity (
	id INTEGER PRIMARY KEY, engine INTEGER, event INTEGER, at INTEGER NOT NULL,
	space TEXT NOT NULL, path TEXT NOT NULL, action TEXT NOT NULL,
	UNIQUE(engine,event));
	INSERT INTO activity(at,space,path,action) VALUES(?, 'visible', 'legacy.txt', 'added')`, at)
	if err != nil {
		legacy.Close()
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	activity, err := OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	defer activity.Close()
	_, err = activity.db.Exec(`INSERT INTO space_access VALUES('hidden', 'hidden');
	INSERT INTO activity(at,space,path,action,device) VALUES
	(?, 'visible', 'report-visible.txt', 'added', 'peer-a'),
	(?, 'visible', 'report-other.txt', 'added', 'peer-b'),
	(?, 'hidden', 'report-hidden.txt', 'added', 'peer-a'),
	(?, 'visible', 'report-after.txt', 'added', 'peer-a')`, at, at, at, at+1)
	if err != nil {
		t.Fatal(err)
	}
	query := ActivityQuery{Term: "report", Device: "peer-a", To: at}
	page, err := activity.Query(ctx, query, false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Path != "report-visible.txt" {
		t.Fatalf("activity query = %+v, err = %v", page, err)
	}
	export, err := activity.Query(ctx, query, true)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := export.WriteCSV(cancelled, &output); err != context.Canceled || output.Len() != 0 {
		t.Fatalf("cancelled CSV was still written: %v", err)
	}
	if err := export.WriteCSV(ctx, &output); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&output).ReadAll()
	if err != nil || len(rows) != 2 || rows[1][2] != page.Items[0].Path || rows[1][4] != "peer-a" {
		t.Fatalf("export rows = %q, err = %v", rows, err)
	}
	old, err := activity.Query(ctx, ActivityQuery{Device: "unknown"}, false)
	if err != nil || len(old.Items) != 1 || old.Items[0].Path != "legacy.txt" {
		t.Fatalf("legacy data = %+v, err = %v", old, err)
	}
}

func TestRecentTransfersSurviveActivityReopen(t *testing.T) {
	root := t.TempDir()
	activity, err := OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, row := range []struct {
		age                 time.Duration
		space, path, action string
	}{
		{24 * time.Hour, "current", "report.md", "applied"},
		{time.Hour, "current", "report.md", "applied"},
		{2 * time.Hour, "current", "notes.md", "applied"},
		{8 * 24 * time.Hour, "current", "expired.md", "applied"},
		{time.Minute, "removed", "old-space.md", "applied"},
		{time.Minute, "current", "failed.md", "failed"},
		{time.Minute, "current", "edited.md", "modified"},
	} {
		_, err := activity.db.Exec(`INSERT INTO activity(at,space,path,action) VALUES(?,?,?,?)`,
			now.Add(-row.age).UnixMilli(), row.space, row.path, row.action)
		if err != nil {
			activity.Close()
			t.Fatal(err)
		}
	}
	if err := activity.Close(); err != nil {
		t.Fatal(err)
	}
	activity, err = OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	defer activity.Close()
	recent := activity.RecentTransfers(context.Background(), []syncthing.Space{{ID: "current"}})
	if len(recent) != 2 || recent[0].Path != "report.md" || recent[0].At.UnixMilli() != now.Add(-time.Hour).UnixMilli() || recent[1].Path != "notes.md" {
		t.Fatalf("unexpected recent transfers: %+v", recent)
	}
}
