package syncthing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestServiceStorageKeepsDefaultAndNASSeparate(t *testing.T) {
	realTempDir := func() string {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	// The service constructs its roots from canonical paths. Windows runners
	// can provide a short alias in TEMP even when the directory is not a link.
	defaultRoot, nasRoot := realTempDir(), realTempDir()
	m := &Manager{root: realTempDir(), spaceRoot: defaultRoot}

	for _, invalid := range []string{filepath.Join(nasRoot, "missing"), m.root, filepath.Dir(defaultRoot)} {
		if err := m.ConfigureNASStorage(invalid); err == nil {
			t.Fatalf("configured invalid NAS root %s", invalid)
		}
	}
	if _, err := m.PrepareServiceSpace(context.Background(), "nas", "photos"); err == nil {
		t.Fatal("used NAS storage without configuring it")
	}
	if err := m.ConfigureNASStorage(nasRoot); err != nil {
		t.Fatal(err)
	}
	for location, root := range map[string]string{"": defaultRoot, "nas": nasRoot} {
		var path string
		var err error
		if location == "nas" {
			path, err = m.prepareNAS("photos", nil)
		} else {
			path, err = m.PrepareServiceSpace(context.Background(), location, "photos")
		}
		if err != nil || path != filepath.Join(root, "photos") {
			t.Fatalf("storage %q resolved to %q: %v", location, path, err)
		}
		if openedRoot := m.ServiceStorageRoot(path); openedRoot != root {
			t.Fatalf("space %q resolved to root %q", path, openedRoot)
		}
		if _, err := m.allowedDir(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.PrepareServiceSpace(context.Background(), "unconfigured", "photos"); err == nil {
		t.Fatal("accepted an unknown storage location")
	}
	for _, invalid := range []string{"../escape", "photos/nested", ".internal", defaultRoot} {
		if _, err := m.prepareNAS(invalid, nil); err == nil {
			t.Fatalf("accepted invalid folder name %q", invalid)
		}
	}
	if err := os.Mkdir(filepath.Join(nasRoot, "photos", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(defaultRoot, "photos", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{nasRoot, filepath.Join(defaultRoot, "photos", "nested")} {
		if _, err := m.allowedDir(invalid); err == nil {
			t.Fatalf("registered a root or nested default path: %q", invalid)
		}
	}
	if err := os.Symlink(defaultRoot, filepath.Join(nasRoot, "linked")); err == nil {
		if _, err := m.prepareNAS("linked", nil); err == nil {
			t.Fatal("accepted a symbolic link as a NAS folder")
		}
	}
}

func TestNASPicker(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{root: filepath.Join(root, "state"), spaceRoot: filepath.Join(root, "default"), nasSpaceRoot: filepath.Join(root, "nas")}
	if err := os.MkdirAll(filepath.Join(m.nasSpaceRoot, "资料", "已有"), 0700); err != nil {
		t.Fatal(err)
	}
	existing := []Space{{Path: filepath.Join(m.nasSpaceRoot, "资料", "已有")}}
	if err := os.WriteFile(filepath.Join(m.nasSpaceRoot, "资料", "文件"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	list, err := m.nasDirectories("资料", "新建", existing)
	if err != nil || list.Selectable || len(list.Names) != 1 || list.Names[0] != "新建" {
		t.Fatalf("%+v %v", list, err)
	}
	path, err := m.prepareNAS("资料/新建", existing)
	if err != nil || path != filepath.Join(m.nasSpaceRoot, "资料", "新建") {
		t.Fatalf("%q %v", path, err)
	}
	if _, err := m.allowedDir(path); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "资料", "资料/已有", "资料/已有/新建", "资料/文件", "../逃逸", "资料//路径", "资料/../新建", "资料/.hidden", "资料\\新建", "/资料", "资料/不存在"} {
		if _, err := m.prepareNAS(bad, existing); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"新建", "已有", "../outside", "a/b", "..", ".stfolder", "a:b"} {
		if _, err := m.nasDirectories("资料", bad, existing); err == nil {
			t.Errorf("created %q", bad)
		}
	}
	if _, err := m.nasDirectories("资料/已有", "不允许", existing); err == nil {
		t.Fatal("entered configured space")
	}
	if err := os.Symlink(filepath.Join(m.nasSpaceRoot, "资料"), filepath.Join(m.nasSpaceRoot, "link")); err == nil {
		if _, err := m.nasDirectories("link", "bad", existing); err == nil {
			t.Fatal("created through symlink")
		}
		if _, err := m.prepareNAS("link/新建", existing); err == nil {
			t.Fatal("accepted linked parent")
		}
	}
}

func TestDescribeStorage(t *testing.T) {
	base := t.TempDir()
	m := &Manager{spaceRoot: filepath.Join(base, "spaces"), nasSpaceRoot: filepath.Join(base, "nas-spaces")}
	nas := filepath.Join(m.nasSpaceRoot, "资料", "项目")
	vol := filepath.Join(m.spaceRoot, "照片")
	s := Snapshot{NASHostRoot: filepath.Join(base, "Sync"), VolumeHostRoot: filepath.Join(base, "volumes", "_data"),
		Spaces: []Space{{Path: nas}, {Path: vol}, {Path: filepath.Join(base, "private", "other")}}}
	m.DescribeStorage(&s)
	if s.Spaces[0].Path != filepath.Join(s.NASHostRoot, "资料", "项目") || s.Spaces[0].ContainerPath != nas || s.Spaces[0].Storage != "nas" {
		t.Fatal(s.Spaces[0])
	}
	if s.Spaces[1].Path != filepath.Join(s.VolumeHostRoot, "照片") || s.Spaces[1].ContainerPath != vol || s.Spaces[1].Storage != "default" {
		t.Fatal(s.Spaces[1])
	}
	if s.Spaces[2].ContainerPath != "" || s.Spaces[2].Path != "other" {
		t.Fatal("unconfigured path disclosed")
	}
	s = Snapshot{Spaces: []Space{{Path: nas}, {Path: vol}}}
	m.DescribeStorage(&s)
	if s.Spaces[0].Path != nas || s.Spaces[1].Path != vol {
		t.Fatal("missing container fallback")
	}
}
