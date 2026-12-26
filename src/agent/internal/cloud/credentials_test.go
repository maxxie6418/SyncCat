package cloud

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestCloudAccountStore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "local", "accounts")
	if items, err := loadAccounts(file); err != nil || len(items) != 0 {
		t.Fatal("missing store")
	}
	items := []Account{
		{ID: "first", Name: "A", Kind: "webdav", URL: "https://example.org/", User: "user", Password: "sensitive-pass"},
		{ID: "second", Name: "B", Kind: "drive", Token: "sensitive-token", ClientSecret: "sensitive-secret"},
	}
	if runtime.GOOS != "windows" {
		if !errors.Is(saveAccounts(file, items), errAccountStore) {
			t.Fatal("unprotected accounts saved")
		}
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected output")
		}
		return
	}
	if err := saveAccounts(file, items); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || bytes.Contains(data, []byte("sensitive")) {
		t.Fatal("unexpected plain data")
	}
	reloaded, err := loadAccounts(file)
	if err != nil || !slices.Equal(items, reloaded) {
		t.Fatal("DPAPI round trip")
	}
	if err := saveAccounts(file, items[1:]); err != nil {
		t.Fatal(err)
	}
	reloaded, err = loadAccounts(file)
	if err != nil || !slices.Equal(items[1:], reloaded) {
		t.Fatal("account removal failed")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = loadAccounts(file); !errors.Is(err, errAccountStore) {
		t.Fatal("accepted modified account data")
	}
}

func TestCloudFailedStorePreservesOriginal(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounts")
	if err := os.WriteFile(file, []byte("old envelope"), 0600); err != nil {
		t.Fatal(err)
	}
	old := accountProtector
	defer func() { accountProtector = old }()
	accountProtector = func([]byte, bool) ([]byte, error) { return nil, errAccountStore }
	if !errors.Is(saveAccounts(file, []Account{{ID: "x"}}), errAccountStore) {
		t.Fatal("unexpected success")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "old envelope" {
		t.Fatal("previous data lost")
	}
}
