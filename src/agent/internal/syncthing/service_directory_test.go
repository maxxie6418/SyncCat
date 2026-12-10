package syncthing

import (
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
	if _, err := m.PrepareServiceSpace("nas", "photos"); err == nil {
		t.Fatal("used NAS storage without configuring it")
	}
	if err := m.ConfigureNASStorage(nasRoot); err != nil {
		t.Fatal(err)
	}
	for location, root := range map[string]string{"": defaultRoot, "nas": nasRoot} {
		path, err := m.PrepareServiceSpace(location, "photos")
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
	if _, err := m.PrepareServiceSpace("unconfigured", "photos"); err == nil {
		t.Fatal("accepted an unknown storage location")
	}
	for _, invalid := range []string{"../escape", "photos/nested", ".internal", defaultRoot} {
		if _, err := m.PrepareServiceSpace("nas", invalid); err == nil {
			t.Fatalf("accepted invalid folder name %q", invalid)
		}
	}
	if err := os.Mkdir(filepath.Join(nasRoot, "photos", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{nasRoot, filepath.Join(nasRoot, "photos", "nested")} {
		if _, err := m.allowedDir(invalid); err == nil {
			t.Fatalf("registered a NAS path outside an immediate child: %q", invalid)
		}
	}
	if err := os.Symlink(defaultRoot, filepath.Join(nasRoot, "linked")); err == nil {
		if _, err := m.PrepareServiceSpace("nas", "linked"); err == nil {
			t.Fatal("accepted a symbolic link as a NAS folder")
		}
	}
}
