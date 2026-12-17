package syncthing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	iconName    = "desktop.ini"
	iconComment = "// SyncCat Explorer icon"
	iconIgnore  = "(?i)/desktop.ini"
)

func (m *Manager) EnableFolderIcons() {
	exe, err := os.Executable()
	if err != nil || m.spaceRoot != "" {
		return
	}
	icon := filepath.Join(filepath.Dir(exe), "SyncCat.exe")
	if f, err := os.Lstat(icon); err == nil && f.Mode().IsRegular() && !strings.ContainsAny(icon, "\r\n%") {
		m.folderIcon = icon
	}
}

func hasIconRules(lines []string) bool {
	i := slices.Index(lines, iconComment)
	return i >= 0 && i+1 < len(lines) && lines[i+1] == iconIgnore
}

func withoutIconRules(lines []string) []string {
	if !hasIconRules(lines) {
		return lines
	}
	i := slices.Index(lines, iconComment)
	return slices.Delete(slices.Clone(lines), i, i+2)
}

func withIconRules(lines []string) []string {
	lines = withoutIconRules(lines)
	i := slices.Index(lines, markerIgnore)
	if i < 0 {
		return lines
	}
	return slices.Insert(slices.Clone(lines), i+1, iconComment, iconIgnore)
}

// Only stamp local, unredirected roots with the current device's own marker.
func (m *Manager) iconRoot(s Space) (*os.Root, *uint16, uint32) {
	if s.MarkerName != spaceMarker || m.device == "" || m.spaceRoot != "" || len(filepath.VolumeName(s.Path)) != 2 {
		return nil, nil, 0
	}
	drive, err := windows.UTF16PtrFromString(filepath.VolumeName(s.Path) + "\\")
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return nil, nil, 0
	}
	path, err := m.allowedDir(s.Path)
	if err != nil || !strings.EqualFold(s.Path, path) {
		return nil, nil, 0
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, 0
	}
	attr, err := windows.GetFileAttributes(ptr)
	if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, nil, 0
	}
	if owned, err := ownedMarker(filepath.Join(path, spaceMarker), m.markerSignature()); err != nil || !owned {
		return nil, nil, 0
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, 0
	}
	return root, ptr, attr
}

func (m *Manager) iconINI(s Space, wasReadOnly bool) []byte {
	text := fmt.Sprintf("\ufeff[.ShellClassInfo]\r\nIconFile=%s\r\nIconIndex=0\r\n; SyncCat %s %t\r\n", m.folderIcon, s.ID, wasReadOnly)
	data, _ := binary.Append(nil, binary.LittleEndian, utf16.Encode([]rune(text)))
	return data
}

var shellNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

func notifyIcon(path *uint16) {
	// SHCNE_UPDATEITEM, SHCNF_PATHW
	shellNotify.Call(0x2000, 5, uintptr(unsafe.Pointer(path)), 0)
}

func (m *Manager) reviewFolderIcon(ctx context.Context, s Space) {
	if s.Issue != "" || s.MarkerName != spaceMarker || m.iconReviews[s.ID] == s.Path || s.Path == "" {
		return
	}
	root, path, attr := m.iconRoot(s)
	if root == nil {
		return
	}
	defer root.Close()
	m.iconReviews[s.ID] = s.Path
	if info, err := root.Lstat(iconName); !errors.Is(err, os.ErrNotExist) {
		// An upgrade can change the embedded icon at the same executable path.
		// Refresh only this folder, once per startup, without rewriting its INI.
		if err == nil {
			if _, owned := m.matchFolderIcon(root, info, s); owned {
				notifyIcon(path)
			}
		}
		return
	}
	// Preserve the original lines verbatim. Verify the engine accepted the
	// guard before creating desktop.ini, even with user negation rules.
	endpoint := "db/ignores?folder=" + url.QueryEscape(s.ID)
	before, err := m.spaceIgnores(ctx, s, nil, nil)
	if err != nil || !slices.Contains(before, markerIgnore) {
		return
	}
	rules := withIconRules(before)
	if slices.Index(rules, iconComment) != slices.Index(rules, markerIgnore)+1 {
		return
	}
	for _, line := range rules[:slices.Index(rules, markerIgnore)] {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "#escape=") {
			return
		}
	}
	if !slices.Equal(before, rules) {
		if err := m.rest(ctx, "POST", endpoint, ignoreRules{Ignore: rules}, nil); err != nil {
			return
		}
		if applied, err := m.markerIgnores(ctx, endpoint); err != nil || !slices.Equal(applied, rules) {
			m.restoreMarkerIgnores(ctx, endpoint, before, rules)
			return
		}
	}
	if !m.createIcon(root, path, attr, s) {
		m.restoreMarkerIgnores(ctx, endpoint, before, rules)
	}
}

func (m *Manager) createIcon(root *os.Root, path *uint16, attr uint32, s Space) bool {
	data := m.iconINI(s, attr&windows.FILE_ATTRIBUTE_READONLY != 0)
	f, err := root.OpenFile(iconName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false
	}
	info, statErr := f.Stat()
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	current, err := root.Lstat(iconName)
	if statErr != nil || err != nil || !os.SameFile(info, current) {
		return false
	}
	ini, err := windows.UTF16PtrFromString(filepath.Join(s.Path, iconName))
	if writeErr != nil || closeErr != nil || err != nil ||
		windows.SetFileAttributes(ini, windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_HIDDEN) != nil ||
		windows.SetFileAttributes(path, attr|windows.FILE_ATTRIBUTE_READONLY) != nil {
		return root.Remove(iconName) != nil
	}
	notifyIcon(path)
	return true
}

func (m *Manager) matchFolderIcon(root *os.Root, info os.FileInfo, s Space) (wasReadOnly, owned bool) {
	if !info.Mode().IsRegular() || info.Size() > 65536 {
		return false, false
	}
	f, err := root.Open(iconName)
	if err != nil {
		return false, false
	}
	defer f.Close()
	opened, statErr := f.Stat()
	if statErr != nil || !os.SameFile(info, opened) {
		return false, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return false, false
	}
	wasReadOnly = bytes.Equal(data, m.iconINI(s, true))
	return wasReadOnly, wasReadOnly || bytes.Equal(data, m.iconINI(s, false))
}

func (m *Manager) detachFolderIcon(ctx context.Context, s Space) {
	root, path, attr := m.iconRoot(s)
	if root == nil {
		return
	}
	defer root.Close()
	info, err := root.Lstat(iconName)
	if err != nil {
		return
	}
	wasReadOnly, owned := m.matchFolderIcon(root, info, s)
	if !owned {
		return
	}
	current, err := root.Lstat(iconName)
	if err != nil || !os.SameFile(info, current) || root.Remove(iconName) != nil {
		return
	}
	if !wasReadOnly {
		_ = windows.SetFileAttributes(path, attr&^windows.FILE_ATTRIBUTE_READONLY)
	}
	notifyIcon(path)
	endpoint := "db/ignores?folder=" + url.QueryEscape(s.ID)
	if rules, err := m.spaceIgnores(ctx, s, nil, nil); err == nil && hasIconRules(rules) {
		m.restoreMarkerIgnores(ctx, endpoint, withoutIconRules(rules), rules)
	}
}
