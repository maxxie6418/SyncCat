package webadmin

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAvailabilityAuthorization(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err = a.db.Exec("INSERT INTO space_access VALUES('hidden','hidden')"); err != nil {
		t.Fatal(err)
	}
	c := Console{Activity: a, Gate: make(chan struct{}, 1)}
	w := httptest.NewRecorder()
	c.getAvailability(w, httptest.NewRequest("GET", "/file/availability?space=hidden&path=test", nil))
	if w.Code != 403 {
		t.Fatalf("expected forbidden, got %d", w.Code)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"../test", "/etc/file", ".stignore", "a/.hidden/file", "sub/../../test", "C:/temp/test", "missing"} {
		if _, err := c.fileAvailability(t.Context(), root, "space", name, 0); err == nil {
			t.Fatal(name)
		}
	}
}

func TestPermissionOutageIsNotRevocation(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := Console{Activity: a, Gate: make(chan struct{}, 1)}
	w := httptest.NewRecorder()
	if c.mayWrite(t.Context(), w, "s") || w.Code != http.StatusForbidden {
		t.Fatal("read-only access did not reject the write")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	if c.mayWrite(t.Context(), w, "s") || w.Code != http.StatusServiceUnavailable {
		t.Fatal("unavailable permissions must block writes without revoking drafts")
	}
	w = httptest.NewRecorder()
	c.withSpace(w, httptest.NewRequest("GET", "/file?space=s", nil), func(context.Context, string, *os.Root) {
		t.Fatal("read allowed with unavailable permissions")
	})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status %d", w.Code)
	}
}

func TestFileWriteRequiresMatchingVersionAndKeepsArchive(t *testing.T) {
	space := t.TempDir()
	root, err := os.OpenRoot(space)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	c := Console{State: t.TempDir()}
	if err := c.replaceFile(t.Context(), root, "space1", "note.txt", strings.NewReader("before"), "", true, "upload"); err != nil {
		t.Fatal(err)
	}
	old, _, err := openRegular(root, "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	original, err := readEditableText(old)
	oldTag := original.tag
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.replaceFile(t.Context(), root, "space1", "note.txt", strings.NewReader("after"), oldTag, false, "edit"); err != nil {
		t.Fatal(err)
	}
	if err := c.replaceFile(t.Context(), root, "space1", "note.txt", strings.NewReader("stale update"), oldTag, false, "edit"); !errors.Is(err, errChanged) {
		t.Fatalf("stale update was not refused: %v", err)
	}
	if err := c.replaceFile(t.Context(), root, "space1", "note.txt", strings.NewReader("overwrite"), "", true, "upload"); err == nil {
		t.Fatal("create-only upload overwrote existing file")
	}
	data, err := root.ReadFile("note.txt")
	if err != nil || string(data) != "after" {
		t.Fatalf("file was not preserved: %v", err)
	}
	archive, err := c.archiveRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	files, err := fs.Glob(archive.FS(), "*.json")
	if err != nil || len(files) != 1 {
		t.Fatalf("expected exactly one archived version: %v", err)
	}
	id := strings.TrimSuffix(files[0], ".json")
	if _, err := readVersion(archive, id, "other-space"); !errors.Is(err, errPath) {
		t.Fatal("archive metadata was visible from another space")
	}
	prior, err := archive.ReadFile(id + ".data")
	if err != nil || string(prior) != "before" {
		t.Fatal("archive did not keep pre-edit contents")
	}
}

func TestDirectoryResolverRefusesInternalPathsAndLinks(t *testing.T) {
	for _, name := range []string{"../another-space", "folder/../../outside", "folder/.stversions/v", "C:local", "folder\\file.txt", "/outside"} {
		if _, err := relativePath(name, false); !errors.Is(err, errPath) {
			t.Errorf("unexpected allowed path: %q", name)
		}
	}
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "out")); err != nil {
		t.Skip("symbolic links unavailable")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if opened, err := openDirectory(root, "out"); err == nil {
		opened.Close()
		t.Fatal("directory link resolved outside the space")
	}
}

func TestSelectedFileMetadataScopesAppliedTime(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := Console{Activity: a}
	file, err := os.CreateTemp(t.TempDir(), "note")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute).UnixMilli()
	record := func(space, name, action string, delta int64) {
		t.Helper()
		if _, err := a.db.Exec(`INSERT INTO activity(at,space,path,action) VALUES(?,?,?,?)`, at+delta, space, name, action); err != nil {
			t.Fatal(err)
		}
	}
	record("a", "sub/note.md", "applied", 0)
	record("b", "sub/note.md", "applied", 1)
	record("a", "note.md", "applied", 2)
	record("a", "sub/note.md", "failed", 3)
	get := func() fileDetails { return c.describeFile(t.Context(), "a", "sub/note.md", file, info) }
	d := get()
	if d.LastAppliedAt != at || (runtime.GOOS == "windows" && d.CreatedAt == 0) {
		t.Fatalf("unexpected details: %+v", d)
	}
	record("a", "sub/note.md", "deleted", 4)
	if get().LastAppliedAt != 0 {
		t.Fatal("reused a deleted file's application time")
	}
	c.Activity = nil
	if get().LastAppliedAt != 0 {
		t.Fatal("inferred sync from filesystem timestamps")
	}
}

func TestDirectoryHintsOnlyForVisibleChildren(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Empty", "Agent/.stfolder", "ZLibrary/Books"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "Agent", "readme.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var cache directoryCache
	page, err := cache.list(root, ".", "", 0)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("list: %v, %d entries", err, len(page.Items))
	}
	for _, item := range page.Items {
		if item.HasDirectories != (item.Name == "ZLibrary") {
			t.Errorf("unexpected folder hint: %+v", item)
		}
	}
}

func TestDirectoryPageKeepsFoldersBeforeFiles(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 201; i++ {
		if _, err := os.MkdirTemp(dir, "folder"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "aaa.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var cache directoryCache
	page, err := cache.list(root, ".", "", 0)
	if err != nil || page.Next != 200 || len(page.Items) != 200 || !page.Items[199].Directory {
		t.Fatalf("first page: next=%d err=%v", page.Next, err)
	}
	page, err = cache.list(root, ".", "", page.Next)
	if err != nil || len(page.Items) != 2 || !page.Items[0].Directory || page.Items[1].Directory || page.Next != 0 {
		t.Fatalf("unexpected second page: %+v %v", page, err)
	}
}
