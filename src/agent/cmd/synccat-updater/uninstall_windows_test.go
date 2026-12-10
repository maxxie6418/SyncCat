package main

import (
	"crypto/sha256"
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallGuard(t *testing.T) {
	for _, tc := range []struct {
		name string
		safe bool
	}{
		{"separate-space", true},
		{"overlap-roaming", false},
		{"overlap-local-legacy", false},
		{"install-inside-space", false},
		{"detached-marker", false},
		{"invalid-config", false},
		{"invalid-config-suffix", false},
		{"missing-space", false},
		{"relative-space", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			install := filepath.Join(base, "program")
			roaming := filepath.Join(base, "roaming")
			local := filepath.Join(base, "local")
			space := filepath.Join(local, "sync")
			config := filepath.Join(roaming, "managed-engine", "config.xml")
			write := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(install, "program.exe"), "program")
			switch tc.name {
			case "overlap-roaming":
				space = install
			case "overlap-local-legacy":
				config = filepath.Join(local, "config.xml")
				space = filepath.Join(install, "sync")
			case "install-inside-space":
				space = base
			case "detached-marker":
				write(filepath.Join(install, "syncthing-notices", ".stfolder"), "marker")
			}
			sample := filepath.Join(space, "original.txt")
			write(sample, "fixture sync data")
			path := space
			if tc.name == "missing-space" {
				path = filepath.Join(base, "missing")
			} else if tc.name == "relative-space" {
				path = "sync"
			}
			folder, err := xml.Marshal(struct {
				XMLName xml.Name `xml:"folder"`
				Path    string   `xml:"path,attr"`
			}{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "invalid-config" {
				write(config, "<configuration")
			} else if tc.name == "invalid-config-suffix" {
				write(config, "<configuration version=\"37\"></configuration><configuration")
			} else {
				write(config, "<configuration version=\"37\">"+string(folder)+"</configuration>")
			}
			err = checkUninstall(install, roaming, local)
			if (err == nil) != tc.safe {
				t.Fatalf("safe = %t, want %t (%v)", err == nil, tc.safe, err)
			}
			data, err := os.ReadFile(sample)
			if err != nil || sha256.Sum256(data) != sha256.Sum256([]byte("fixture sync data")) {
				t.Fatal("sync file changed during the uninstall check")
			}
		})
	}
}
