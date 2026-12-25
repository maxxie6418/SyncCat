package webadmin

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestActivitySnapshotRefresh(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenActivity(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()
	spaces := []syncthing.Space{{ID: "s"}}
	now := time.Now().UnixMilli()
	if _, err = a.db.Exec(`INSERT INTO activity(at,space,path,action) VALUES
 (?,'s','a','applied'),(?,'s','b','applied'),(?,'s','a','applied'),
 (?,'s','future','applied'),(?,'other','c','applied')`, now, now, now-1000, now+60000, now); err != nil {
		t.Fatal(err)
	}
	query := ActivityQuery{Group: true, Space: "s"}
	check := func(n int) {
		t.Helper()
		page, err := a.Query(ctx, query, false)
		recent := a.RecentTransfers(ctx, spaces)
		if err != nil || len(page.Items) != n || len(recent) != min(2, n) {
			t.Fatalf("page=%+v recent=%+v err=%v", page, recent, err)
		}
		if n > 0 {
			if recent[0].Path != "a" || page.Items[0].Path != "b" {
				t.Fatalf("ordering changed: %+v %+v", recent, page)
			}
			page.Items[0].Path = "mutated"
			recent[0].Path = "mutated"
		}
	}
	check(3)
	check(3)
	if a.recent.Load() == nil || a.grouped.Load() == nil {
		t.Fatal("missing snapshots")
	}
	if got := a.RecentTransfers(ctx, []syncthing.Space{{ID: "other"}}); len(got) != 1 || got[0].Path != "c" {
		t.Fatal(got)
	}
	check(3)
	if _, err = a.db.Exec("INSERT INTO space_access VALUES('s','hidden')"); err != nil {
		t.Fatal(err)
	}
	check(0)
	other, err := OpenActivity(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.db.Exec("DELETE FROM space_access"); err != nil {
		t.Fatal(err)
	}
	check(3)
	if _, err = a.db.Exec("DELETE FROM activity WHERE space='s'"); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestBurstInsertsAndPaging(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	files := make([]syncthing.FileEvent, 240)
	now := time.Now()
	for i := range files {
		files[i] = syncthing.FileEvent{ID: i + 1, Space: "s", Path: fmt.Sprintf("dir%d/a", i), Action: "added", At: now}
	}
	files[0].Path = "../hidden"
	files[1].Path = "a.sync-conflict-20261212-123456-ABCDEFG.txt"
	for i := 2; i < 26; i++ {
		files[i].Path = fmt.Sprintf("dir239/%d", i)
	}
	for range 2 {
		if err := a.insertFiles(ctx, tx, 1, files); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	q := ActivityQuery{Group: true}
	page, err := a.Query(ctx, q, false)
	if err != nil || page.Next != 200 || len(page.Items) != 223 || page.Items[0].BatchTotal != 25 {
		t.Fatalf("first page: %d %d %v", page.Next, len(page.Items), err)
	}
	q.Offset = 200
	page, err = a.Query(ctx, q, false)
	if err != nil || page.Next != 0 || len(page.Items) != 15 || page.Items[14].Action != "conflict-detected" {
		t.Fatalf("next page: %+v %v", page, err)
	}
	page, err = a.Query(ctx, q, true)
	if err != nil || len(page.Items) != 239 {
		t.Fatalf("export: %d %v", len(page.Items), err)
	}
}

func TestDirectorySnapshotAndCancellation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const conflict = "a.sync-conflict-20261212-123456-ABCDEFG.txt"
	if err := root.WriteFile(conflict, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("b.txt", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	var cache directoryCache
	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}
	cache.last.Store(&directorySnapshot{info, "", []string{conflict, "b.txt"}, time.Now().Add(time.Second)})
	page, err := cache.list(root, ".", "", 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].Size != 4 {
		t.Fatal(page, err)
	}
	page, err = cache.list(root, ".", "B.TXT", 1)
	if err != nil || len(page.Items) != 0 {
		t.Fatal(page, err)
	}
	cache.last.Store(&directorySnapshot{info, "", []string{conflict, "b.txt"}, time.Now().Add(time.Second)})
	if err := root.Rename("b.txt", "c.txt"); err != nil {
		t.Fatal(err)
	}
	updated := time.Now().Add(time.Minute)
	if err := root.Chtimes(".", updated, updated); err != nil {
		t.Fatal(err)
	}
	page, err = cache.list(root, ".", "", 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "c.txt" {
		t.Fatal(page, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if len(conflicts(ctx, root)) != 0 || len(conflicts(t.Context(), root)) != 1 {
		t.Fatal("unexpected conflict results")
	}
}

func BenchmarkActivityHistory(b *testing.B) {
	a, err := OpenDesktopActivity(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	_, err = a.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<25000)
 INSERT INTO activity(at,space,path,action,device)
 SELECT ?-i/3,'s',printf('library/images/%06d.info/metadata.json',i),'applied','p' FROM n`, time.Now().UnixMilli())
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"cold", "warm"} {
		b.Run("recent/"+mode, func(b *testing.B) {
			spaces := []syncthing.Space{{ID: "s"}}
			a.RecentTransfers(b.Context(), spaces)
			for b.Loop() {
				if mode == "cold" {
					a.recent.Store(nil)
				}
				if len(a.RecentTransfers(b.Context(), spaces)) != 12 {
					b.Fatal("missing recent items")
				}
			}
		})
		b.Run("group/"+mode, func(b *testing.B) {
			q := ActivityQuery{Group: true}
			if _, err := a.Query(b.Context(), q, false); err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if mode == "cold" {
					a.grouped.Store(nil)
				}
				if page, err := a.Query(b.Context(), q, false); err != nil || len(page.Items) != 200 {
					b.Fatal("invalid grouped page", err)
				}
			}
		})
	}
}
