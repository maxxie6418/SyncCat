package webadmin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreationWindow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "new.pdf"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, info, err := openRegular(root, "new.pdf")
	if err != nil {
		t.Fatal(err)
	}
	created := creationTime(file, info)
	file.Close()
	now := time.Now()
	if recentlyCreated(root, "new.pdf", now.Add(2*time.Minute)) || recentlyCreated(root, "missing", now) || recentlyCreated(root, "new.pdf", now.Add(-time.Minute)) {
		t.Fatal("accepted stale, missing or future metadata")
	}
	if created > 0 && !recentlyCreated(root, "new.pdf", now.Add(10*time.Second)) {
		t.Fatal("missed new file")
	}
}

func TestFileEventClassificationAndRelatedBatches(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()
	_, err = a.db.Exec(`INSERT INTO activity(at,space,path,action) VALUES
 (1000,'other','a.pdf','added'),(2000,'s','a.pdf','modified'),
 (3000,'s','a.pdf','modified'),(4000,'s','a.pdf','deleted'),(5000,'s','a.pdf','modified'),
 (6000,'s','b.pdf','recent-create'),(7000,'s','b.pdf','recent-create');
 INSERT INTO sync_batches(space,device,started,at,state,initial,bytes,remaining,deletes) VALUES
 ('s','peer',7000,9000,'complete',1,99,0,0),
 ('other','peer',7000,9000,'complete',1,99,0,0),
 ('s','peer',7000,9000,'complete',1,88,0,0),
 ('s','peer',90000,91000,'complete',1,99,0,0);`)
	if err != nil {
		t.Fatal(err)
	}
	grouped, err := a.Query(ctx, ActivityQuery{Space: "s", Action: "change", Group: true}, false)
	if err != nil || len(grouped.Items) != 1 || grouped.Items[0].ID != 2 {
		t.Fatal("unexpected grouped history", grouped, err)
	}
	for action, want := range map[string][]int64{"added": {6, 5}, "modified": {7, 3}, "change": {2}} {
		page, err := a.Query(ctx, ActivityQuery{Action: action, Space: "s"}, false)
		if err != nil || len(page.Items) != len(want) {
			t.Fatalf("%s: %+v %v", action, page, err)
		}
		for i, id := range want {
			if page.Items[i].ID != id || page.Items[i].Action != action {
				t.Fatalf("%s: %+v", action, page)
			}
		}
	}
	detail := syncDetail{Size: 99}
	if err = a.relatedBatches(ctx, "s", "a.pdf", 0, &detail); err != nil || detail.Event == nil || detail.Event.ID != 5 || len(detail.Related) != 1 || detail.Related[0].ID != 1 {
		t.Fatalf("latest: %+v %v", detail, err)
	}
	detail = syncDetail{Size: 99}
	if err = a.relatedBatches(ctx, "s", "a.pdf", 6, &detail); err != nil || detail.Event != nil || len(detail.Related) != 0 {
		t.Fatal("cross-path match")
	}
	detail = syncDetail{Size: 99}
	if err = a.relatedBatches(ctx, "s", "a.pdf", 2, &detail); err != nil || detail.Event == nil || detail.Event.Action != "change" || len(detail.Related) != 0 {
		t.Fatal("wrong historical observation")
	}
}
