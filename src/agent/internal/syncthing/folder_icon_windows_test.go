package syncthing

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestExplorerIcons(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires the pinned Windows engine")
	}
	base := engineTempDir(t)
	ctx := t.Context()
	m, err := New(binary, filepath.Join(base, "app"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.nativeSync = false
	if err = m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, m)
	shell, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installed := os.Getenv("SYNCCAT_TEST_SHELL")
	if installed != "" {
		shell = installed
	}
	m.folderIcon = shell
	for _, scenario := range []string{"normal", "readOnly", "custom", "edited", "existing"} {
		t.Run(scenario, func(t *testing.T) {
			dir := filepath.Join(base, "资料 "+scenario)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			ino := filepath.Join(dir, iconName)
			ptr, _ := windows.UTF16PtrFromString(dir)
			if scenario == "readOnly" {
				if err := windows.SetFileAttributes(ptr, windows.FILE_ATTRIBUTE_READONLY); err != nil {
					t.Fatal(err)
				}
			}
			orig, _ := windows.GetFileAttributes(ptr)
			custom := []byte("unrelated settings")
			if scenario == "custom" {
				if err := os.WriteFile(ino, custom, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "existing" {
				m.folderIcon = ""
			}
			added, err := m.Action(ctx, Request{Action: "add_space", Path: dir})
			if err != nil {
				t.Fatal(err)
			}
			id := added.(AddSpaceResult).SpaceID
			if scenario == "existing" {
				m.folderIcon = shell
				m.Snapshot(ctx)
			}
			check := func() []string {
				v, err := m.Action(ctx, Request{Action: "space_ignores", ID: id})
				if err != nil {
					t.Fatal(err)
				}
				return v.([]string)
			}
			rules := check()
			data, err := os.ReadFile(ino)
			if err != nil {
				t.Fatalf("missing desktop.ini %v, rules %q", err, rules)
			}
			if scenario == "custom" {
				if !bytes.Equal(data, custom) || hasIconRules(rules) {
					t.Fatal("existing desktop.ini modified")
				}
			} else {
				if !hasIconRules(rules) || !bytes.Equal(data, m.iconINI(Space{ID: id}, scenario == "readOnly")) {
					t.Fatalf("wrong managed icon or rules %q", rules)
				}
				filePtr, _ := windows.UTF16PtrFromString(ino)
				attr, _ := windows.GetFileAttributes(filePtr)
				folder, _ := windows.GetFileAttributes(ptr)
				if attr&windows.FILE_ATTRIBUTE_HIDDEN == 0 || attr&windows.FILE_ATTRIBUTE_SYSTEM == 0 || folder&windows.FILE_ATTRIBUTE_READONLY == 0 {
					t.Fatal("Explorer flags missing")
				}
				if _, err := m.Action(ctx, Request{Action: "space_ignores", ID: id, Previous: rules, Ignore: []string{"!*.ini", "*.tmp"}}); err != nil {
					t.Fatal(err)
				}
				if got := check(); !slices.Equal(got, []string{markerIgnore, iconComment, iconIgnore, "!*.ini", "*.tmp"}) {
					t.Fatalf("lost protection %q", got)
				}
				if scenario == "normal" {
					if installed != "" {
						checkShellIcon(t, ptr, shell, true)
					}
					if err := os.WriteFile(filepath.Join(dir, "example.txt"), []byte("sample"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := m.rest(ctx, "POST", "db/scan?folder="+id, nil, nil); err != nil {
						t.Fatal(err)
					}
					waitForPeer(t, "only example.txt indexed", func() bool {
						spaces := m.Snapshot(ctx).Spaces
						if len(spaces) != 1 {
							return false
						}
						v := spaces[0]
						return v.LocalFiles != nil && *v.LocalFiles == 1 && v.LocalBytes != nil && *v.LocalBytes == 6
					})
				}
				if scenario == "edited" {
					f, err := os.OpenFile(ino, os.O_WRONLY|os.O_TRUNC, 0)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = f.Write(custom); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
			}
			if _, err = m.Action(ctx, Request{Action: "remove_space", ID: id}); err != nil {
				t.Fatal(err)
			}
			if scenario == "edited" || scenario == "custom" {
				if data, _ := os.ReadFile(ino); !bytes.Equal(data, custom) {
					t.Fatal("user customization removed")
				}
				return
			}
			if _, err := os.Stat(ino); !os.IsNotExist(err) {
				t.Fatal("icon still present")
			}
			if installed != "" && scenario == "normal" {
				checkShellIcon(t, ptr, shell, false)
			}
			now, _ := windows.GetFileAttributes(ptr)
			if orig&windows.FILE_ATTRIBUTE_READONLY != now&windows.FILE_ATTRIBUTE_READONLY {
				t.Fatal("original flags not restored")
			}
			rulesData, _ := os.ReadFile(filepath.Join(dir, ".stignore"))
			if bytes.Contains(rulesData, []byte(iconComment)) || !bytes.Contains(rulesData, []byte("*.tmp")) {
				t.Fatalf("failed to restore rules: %s", rulesData)
			}
		})
	}
}

func checkShellIcon(t *testing.T, path *uint16, shell string, want bool) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	var info struct {
		Icon       uintptr
		Index      int32
		Attributes uint32
		Name       [260]uint16
		Type       [80]uint16
	}
	// SHGFI_ICONLOCATION asks Explorer which file contains the icon.
	result, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHGetFileInfoW").Call(uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0x1000)
	name := windows.UTF16ToString(info.Name[:])
	t.Logf("Explorer icon %q, index %d", name, info.Index)
	if result == 0 || strings.EqualFold(name, shell) != want {
		t.Fatalf("expected SyncCat icon: %t", want)
	}
}
