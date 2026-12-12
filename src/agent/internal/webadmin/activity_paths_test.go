package webadmin

import (
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestActivityDoesNotPublishDotPaths(t *testing.T) {
	state := t.TempDir()
	web, err := OpenActivity(state)
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	ctx := t.Context()
	for _, name := range []string{"notes/today.md", ".git/HEAD", "vault/.obsidian/config.json"} {
		if _, err := web.db.ExecContext(ctx, "INSERT INTO activity(at,space,path,action) VALUES(?, 's', ?, 'applied')", time.Now().UnixMilli(), name); err != nil {
			t.Fatal(err)
		}
	}
	for _, group := range []bool{false, true} {
		page, err := web.Query(ctx, ActivityQuery{Group: group}, false)
		if err != nil || len(page.Items) != 1 || page.Items[0].Path != "notes/today.md" {
			t.Fatalf("dot path leaked in Web activity: %+v, %v", page, err)
		}
	}
	recent := web.RecentTransfers(ctx, []syncthing.Space{{ID: "s"}})
	if len(recent) != 1 || recent[0].Path != "notes/today.md" {
		t.Fatal("unexpected Web recent files")
	}
}

func TestActivityLongPath(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := &Console{Activity: a}
	name := strings.Repeat("directory/", 135) + "file.txt"
	c.logFileAction(t.Context(), "s", name, "edit")
	page, err := a.Query(t.Context(), ActivityQuery{}, false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Path != name {
		t.Fatalf("supported long path was not recorded: %v", err)
	}
}

func TestDesktopActivityScope(t *testing.T) {
	state := t.TempDir()
	a, err := OpenDesktopActivity(state)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := &Console{Activity: a}
	for _, name := range []string{".git/HEAD", "vault/.obsidian/config.json"} {
		c.logFileAction(t.Context(), "s", name, "applied")
		if _, err := relativePath(name, false); err == nil {
			t.Fatal("activity visibility must not grant file access")
		}
	}
	for _, name := range []string{"../file", "/abs", ".syncCat/private", ".stversions/old", "x/.stignore", ".stfolder/id", ".syncthing.file.tmp", "x\\file", "x\nfile", strings.Repeat("dir/", 1024) + "file"} {
		c.logFileAction(t.Context(), "s", name, "applied")
	}
	page, err := a.Query(t.Context(), ActivityQuery{}, false)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("local scope: %v %v", page, err)
	}
	if got := a.RecentTransfers(t.Context(), []syncthing.Space{{ID: "s"}}); len(got) != 2 {
		t.Fatalf("local recent files: %v", got)
	}
}
