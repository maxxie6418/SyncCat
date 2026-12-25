package syncthing

import (
	"path/filepath"
	"testing"
)

func TestArchiveRootBounds(t *testing.T) {
	root := t.TempDir()
	m := Manager{root: t.TempDir(), spaceRoot: root, nasSpaceRoot: t.TempDir()}
	for _, name := range []string{"default", "nas"} {
		base, err := m.archiveBase(name)
		if err != nil {
			t.Fatal(err)
		}
		v := Versioning{FSPath: filepath.Join(base, archiveLeaf("s"), "versions")}
		if m.UsesManagedArchive("other", v) {
			t.Fatal("cross-space path")
		}
		if _, err := m.OpenArchiveDirectory(t.Context(), "s", v, true); err == nil {
			t.Fatal("unclaimed path")
		}
		if m.checkArchiveOverlap(v.FSPath) == nil {
			t.Fatal("nested sync space")
		}
	}
	for _, dir := range []string{root, m.nasSpaceRoot, "../nas", "", m.root} {
		if _, err := m.archiveBase(dir); err == nil {
			t.Fatal("accepted unauthorized web input")
		}
	}
	if hasArchiveCapacity(0, 1<<30, true) || hasArchiveCapacity(1<<30, 1<<30, false) {
		t.Fatal("full or unavailable storage accepted")
	}
}
