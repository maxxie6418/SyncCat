package webadmin

import (
	"context"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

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
