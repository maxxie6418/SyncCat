package webadmin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	oldTag, err := fileTag(old)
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
