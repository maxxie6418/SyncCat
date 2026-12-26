package main

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableCloudFiles(t *testing.T) {
	for _, tc := range []struct {
		name, omit, extra string
	}{
		{name: "complete"},
		{name: "missing tool", omit: "rclone.exe"},
		{name: "missing license", omit: "rclone-LICENSE.txt"},
		{name: "duplicate tool", extra: "RCLONE.exe"},
		{name: "unexpected path", extra: "other/rclone.exe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "*.zip")
			if err != nil {
				t.Fatal(err)
			}
			w := zip.NewWriter(file)
			for _, name := range append(append([]string{}, programFiles...), tc.extra) {
				if name == "" || name == tc.omit {
					continue
				}
				item, err := w.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(item, name); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			err = unpackPortable(file.Name(), dir)
			if tc.omit != "" || tc.extra != "" {
				if err == nil {
					t.Fatal("invalid portable package accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"synccat-agent.exe", "rclone.exe", "rclone-LICENSE.txt"} {
				if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != name {
					t.Fatalf("invalid installed file %s: %v", name, err)
				}
			}
			checkCloudRollback(t, file.Name(), false)
			checkCloudRollback(t, file.Name(), true)
		})
	}
}

// Force a post-install launch failure without running any executable.
// Rollback must also remove cloud files absent from an older folder.
func checkCloudRollback(t *testing.T, archive string, priorCloud bool) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "syncthing-notices"), 0700); err != nil {
		t.Fatal(err)
	}
	absent := func(name string) bool {
		return !priorCloud && (name == "rclone.exe" || name == "rclone-LICENSE.txt")
	}
	for _, name := range programFiles {
		if !absent(name) {
			if err := os.WriteFile(filepath.Join(root, name), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := installPortable(archive, filepath.Join(root, "missing.exe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failure to launch missing executable: %v", err)
	}
	for _, name := range programFiles {
		data, err := os.ReadFile(filepath.Join(root, name))
		if absent(name) && os.IsNotExist(err) {
			continue
		}
		if absent(name) || err != nil || string(data) != "old" {
			t.Fatalf("rollback did not restore %s: %v", name, err)
		}
	}
}
