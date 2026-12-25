package syncthing

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Match New and NewService even when the runner uses a short Windows TEMP path.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestArchiveRootBounds(t *testing.T) {
	root := canonicalTempDir(t)
	m := Manager{root: canonicalTempDir(t), spaceRoot: root, nasSpaceRoot: canonicalTempDir(t)}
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

func TestArchiveBaseWindowsCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows file name normalization")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(base, "History"), 0700); err != nil {
		t.Fatal(err)
	}
	m := Manager{root: filepath.Join(base, "state")}
	candidate := filepath.Join(base, "history")
	if _, err = os.Stat(candidate); err != nil {
		t.Skip("case-sensitive filesystem")
	}
	if got, err := m.archiveBase(candidate); err != nil || got != candidate {
		t.Fatalf("expected configured archive path, got %q, %v", got, err)
	}
	m.root = filepath.Join(base, "History")
	if _, err = m.archiveBase(candidate); err == nil {
		t.Fatal("accepted application data directory")
	}
}
