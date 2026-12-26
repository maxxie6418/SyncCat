package syncthing

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFocusLifecycle(t *testing.T) {
	root := engineTempDir(t)
	m := Manager{root: t.TempDir()}
	space := Space{ID: "a", Path: root}
	path := filepath.Join(root, "笔记")
	if os.Mkdir(path, 0700) != nil || os.WriteFile(filepath.Join(root, "普通文件"), nil, 0600) != nil {
		t.Fatal("sample")
	}
	add := func(p string) error { _, e := m.focus(space, NativeRequest{Kind: "focus_add", Path: p}); return e }
	list := func() []string {
		value, e := m.focus(space, NativeRequest{Kind: "focus"})
		if e != nil {
			t.Fatal(e)
		}
		return value.(map[string]any)["paths"].([]string)
	}
	for _, p := range []string{"普通文件", "../", ".", ".stfolder", "笔记/..", "不存在"} {
		if add(p) == nil {
			t.Fatal("invalid directory", p)
		}
	}
	if os.Symlink(t.TempDir(), filepath.Join(root, "link")) == nil && add("link") == nil {
		t.Fatal("symlink")
	}
	for _, p := range []string{"笔记", "", "笔记"} {
		if err := add(p); err != nil {
			t.Fatal(err)
		}
	}
	m = Manager{root: m.root}
	space.Label = "改名"
	if !slices.Equal(list(), []string{"", "笔记"}) {
		t.Fatal("restart")
	}
	space.Path = t.TempDir()
	if len(list()) > 0 {
		t.Fatal("reused space id")
	}
	space.Path = root
	if os.Remove(path) != nil {
		t.Fatal("remove")
	}
	for _, p := range []string{"笔记", "unknown"} {
		if _, err := m.focus(space, NativeRequest{Kind: "focus_scan", Path: p}); err == nil || len(m.scans) != 0 {
			t.Fatal("unexpected scan")
		}
	}
	if _, err := m.focus(space, NativeRequest{Kind: "focus_remove", Path: "笔记"}); err != nil || len(list()) != 1 {
		t.Fatal("unfocus")
	}
	if m.forgetFocus("a") != nil || len(list()) != 0 {
		t.Fatal("remove space")
	}
	for _, kind := range []string{"focus_add", "focus_remove", "focus_scan"} {
		if !(NativeRequest{Kind: kind}).Write() {
			t.Fatal("unprotected focus action")
		}
	}
}
