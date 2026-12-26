//go:build darwin || linux

package cloud

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the same rclone arguments and account environment as production,
// with a local stand-in that cannot contact a provider or perform a deletion.
func TestCloudOAuthFileReplacement(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "rclone")
	script := []byte(`#!/bin/sh
set -eu
while [ "${1#--}" != "$1" ]; do shift; done
case "$1" in
  lsjson)
    test "$2" = cloud:
    echo '[{"Name":"single.txt","ID":"original","Size":8,"IsDir":false}]'
    ;;
  copyto)
    test "$#" = 5
    test "$2" = "$PWD/single.txt"
    test "$3" = cloud:single.txt
    test "$4" = --ignore-times
    test "$5" = --inplace
    printf '%s' "$RCLONE_CONFIG_CLOUD_TYPE" > operation
    ;;
  *) exit 1 ;;
esac
`)
	if err := os.WriteFile(tool, script, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(path, "single.txt")
	if err := os.WriteFile(source, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	oldPath, oldHash := rcloneExecutable, ToolSHA256
	t.Cleanup(func() { rcloneExecutable, ToolSHA256 = oldPath, oldHash })
	rcloneExecutable = func() (string, error) { return tool, nil }
	sum := sha256.Sum256(script)
	ToolSHA256 = hex.EncodeToString(sum[:])
	for _, kind := range []string{"drive", "dropbox"} {
		t.Run(kind, func(t *testing.T) {
			a := Account{Kind: kind, ClientID: "test", ClientSecret: "test", Token: `{"access_token":"test","refresh_token":"test"}`}
			r := Request{Action: "upload", Local: source}
			if err := moveFiles(t.Context(), a, r, nil); !errors.Is(err, errExists) {
				t.Fatalf("unexpected replacement without consent: %v", err)
			}
			r.Overwrite = true
			if err := moveFiles(t.Context(), a, r, nil); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "operation"))
			if err != nil || string(got) != kind {
				t.Fatal("replacement did not update the original object")
			}
		})
	}
}
