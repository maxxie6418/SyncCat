package syncthing

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRevertLive(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires local official engine")
	}
	root := engineTempDir(t)
	ctx := t.Context()
	m, e := New(binary, filepath.Join(root, "state"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if e != nil {
		t.Fatal(e)
	}
	m.nativeSync = false
	defer m.Close()
	if e = m.Start(ctx); e != nil {
		t.Fatal(e)
	}
	waitReady(t, m)
	dir := filepath.Join(root, "data")
	if e = os.MkdirAll(filepath.Join(dir, "photos"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "photos", "a.txt"), []byte("sample"), 0600); e != nil {
		t.Fatal(e)
	}
	added, e := m.Action(ctx, Request{Action: "add_space", Path: dir, Label: "isolated"})
	if e != nil {
		t.Fatal(e)
	}
	id := added.(AddSpaceResult).SpaceID
	time.Sleep(2 * time.Second)
	if e = m.rest(ctx, "PATCH", "config/folders/"+id, map[string]string{"type": "receiveonly"}, nil); e != nil {
		t.Fatal(e)
	}
	time.Sleep(2 * time.Second)
	if e = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "photos", "a.txt"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = m.rest(ctx, "POST", "db/scan?folder="+id, nil, nil); e != nil {
		t.Fatal(e)
	}
	time.Sleep(time.Second)
	q := NativeRequest{Space: id, Kind: "revert"}
	plan, e := m.Native(ctx, &q)
	if e != nil {
		t.Fatal(e)
	}
	summary := plan.(map[string]any)
	if len(summary["items"].([]revertItem)) != 2 {
		t.Fatal("incomplete list")
	}
	q.Revert = &RevertRequest{Revision: summary["revision"].(string), Confirm: id, SkipBackup: true}
	if _, e = m.Native(ctx, &q); !errors.Is(e, errNative) {
		t.Fatal("accepted skip without confirmation")
	}
	q.Revert.SkipBackup = false
	q.Revert.Revision = strings.Repeat("0", 64)
	if _, e = m.Native(ctx, &q); !errors.Is(e, errRevertStale) {
		t.Fatalf("accepted stale preview: %v", e)
	}
	if entries, e := os.ReadDir(filepath.Join(m.root, "revert-backups")); e != nil || len(entries) != 0 {
		t.Fatal("stale backup remains")
	}
	q.Revert.Revision = summary["revision"].(string)
	backupDir := filepath.Join(m.root, "revert-backups")
	if e = os.Remove(backupDir); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(backupDir, []byte("block"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Native(ctx, &q); !errors.Is(e, errRevertBackup) {
		t.Fatalf("backup failure: %v", e)
	}
	if _, e = os.Stat(filepath.Join(dir, "new.txt")); e != nil {
		t.Fatal("reverted despite failed backup")
	}
	if e = os.Remove(backupDir); e != nil {
		t.Fatal(e)
	}
	out, e := m.Native(ctx, &q)
	if e != nil {
		t.Fatal(e)
	}
	backup := out.(map[string]any)["backup"].(string)
	if backup == "" {
		t.Fatal("missing backup")
	}
	for name, want := range map[string]string{"new.txt": "new", "photos/a.txt": "changed"} {
		data, e := os.ReadFile(filepath.Join(m.root, backup, "files", name))
		if e != nil || string(data) != want {
			t.Fatal("incomplete backup")
		}
	}
	waitForPeer(t, "removed added file", func() bool { _, e := os.Stat(filepath.Join(dir, "new.txt")); return errors.Is(e, os.ErrNotExist) })
}

func TestRevertClassification(t *testing.T) {
	local := revertFile{Name: "a", Type: "FILE_INFO_TYPE_FILE", LocalFlags: flagLocalReceiveOnly}
	global := local
	global.LocalFlags = 0
	if got, e := revertKind(&local, &global); e != nil || got != "覆盖" {
		t.Fatal("overwrite")
	}
	local.Deleted = true
	if got, e := revertKind(&local, &global); e != nil || got != "恢复" {
		t.Fatal("restore")
	}
	local.Deleted = false
	global.Deleted = true
	if got, e := revertKind(&local, &global); e != nil || got != "删除" {
		t.Fatal("delete")
	}
	local.LocalFlags = 0
	if _, e := revertKind(&local, &global); e == nil {
		t.Fatal("not locally changed")
	}
	if _, e := revertKind(&local, nil); e == nil {
		t.Fatal("missing global state")
	}
}

func TestRevertDiskRecheck(t *testing.T) {
	dir := t.TempDir()
	src, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	if e = src.WriteFile("a", []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	stat, e := revertDiskState(src, "a", false)
	if e != nil {
		t.Fatal(e)
	}
	seen := map[string]os.FileInfo{"a": stat, "gone": nil}
	if e = verifyRevertDisk(t.Context(), src, seen); e != nil {
		t.Fatal(e)
	}
	if e = src.WriteFile("gone", []byte("back"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = verifyRevertDisk(t.Context(), src, seen); !errors.Is(e, errRevertStale) {
		t.Fatal("returning file accepted")
	}
	delete(seen, "gone")
	if e = src.WriteFile("a", []byte("longer"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = verifyRevertDisk(t.Context(), src, seen); !errors.Is(e, errRevertStale) {
		t.Fatal("changed file accepted")
	}
}
func TestRevertLink(t *testing.T) {
	dir := t.TempDir()
	src, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	if e = src.Mkdir("original", 0700); e != nil {
		t.Fatal(e)
	}
	if e = src.Symlink("original", "link"); e != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(e)
		}
		// A directory junction does not require developer mode or elevated privileges.
		mk := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "link", "original")
		mk.Dir = dir
		if e = mk.Run(); e != nil {
			t.Fatal(e)
		}
	}
	m := Manager{root: canonicalTempDir(t)}
	if _, err := m.archiveBase(filepath.Join(dir, "link")); err == nil {
		t.Fatal("linked archive accepted")
	}
	if _, e = revertDiskState(src, "link", false); e == nil {
		t.Fatal("link allowed")
	}
	if _, e = revertDiskState(src, "link/missing", true); e == nil {
		t.Fatal("linked parent allowed")
	}
}
