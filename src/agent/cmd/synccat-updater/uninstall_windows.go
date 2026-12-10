package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

var uninstallBundleID = "app.synccat.desktop"
var errUnsafeUninstall = errors.New("cannot verify the installation is outside sync spaces")

// NSIS calls this read-only guard before removing program files.
func uninstall(args []string) int {
	if len(args) != 1 || args[0] != uninstallBundleID {
		return 2
	}
	exe, err := os.Executable()
	if err != nil {
		return 2
	}
	install := filepath.Dir(exe)
	marker, err := os.ReadFile(filepath.Join(install, ".synccat-installed"))
	if err != nil || strings.TrimSpace(string(marker)) != "nsis-manual-cleanup-v1" {
		return 2
	}
	roaming, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return 2
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return 2
	}
	if err := checkUninstall(install, filepath.Join(roaming, uninstallBundleID), filepath.Join(local, uninstallBundleID)); err != nil {
		return 2
	}
	return 0
}

func checkUninstall(install string, profiles ...string) error {
	info, err := os.Lstat(install)
	if err != nil || !info.IsDir() || isReparsePoint(info) {
		return errUnsafeUninstall
	}
	// Windows can present the same directory with an 8.3 name or a junction
	// above it. Verify its physical ancestors after rejecting a linked target.
	install, err = filepath.EvalSymlinks(install)
	if err != nil {
		return err
	}
	installChain, err := directoryChain(install)
	if err != nil {
		return err
	}
	// The shipped resource directory is the only child directory that NSIS edits.
	// Refuse reparse points and legacy or detached space markers at all targets.
	for _, target := range []string{install, filepath.Join(install, "syncthing-notices")} {
		info, err := os.Lstat(target)
		if target != install && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() || isReparsePoint(info) {
			return errUnsafeUninstall
		}
		for dir := target; ; dir = filepath.Dir(dir) {
			for _, marker := range []string{".syncCat", ".stfolder", ".syncCat.pending"} {
				if _, err := os.Lstat(filepath.Join(dir, marker)); !errors.Is(err, fs.ErrNotExist) {
					return errUnsafeUninstall
				}
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	for _, profile := range profiles {
		paths, err := configuredUninstallSpaces(profile)
		if err != nil {
			return err
		}
		for _, path := range paths {
			if !filepath.IsAbs(path) {
				return errUnsafeUninstall
			}
			path, err := filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			spaceChain, err := directoryChain(path)
			if err != nil {
				return err
			}
			// Match by directory identity, including aliases via a different drive.
			for _, item := range installChain {
				if os.SameFile(item, spaceChain[0]) {
					return errUnsafeUninstall
				}
			}
			for _, item := range spaceChain {
				if os.SameFile(item, installChain[0]) {
					return errUnsafeUninstall
				}
			}
		}
	}
	return nil
}

func directoryChain(path string) ([]fs.FileInfo, error) {
	var result []fs.FileInfo
	for dir := path; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return nil, errUnsafeUninstall
		}
		result = append(result, info)
		if filepath.Dir(dir) == dir {
			return result, nil
		}
	}
}

func configuredUninstallSpaces(profile string) ([]string, error) {
	root, err := os.OpenRoot(profile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	engineDir, err := root.Lstat("managed-engine")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if engineDir != nil && (!engineDir.IsDir() || isReparsePoint(engineDir)) {
		return nil, errUnsafeUninstall
	}
	var paths []string
	for _, name := range []string{"config.xml", filepath.Join("managed-engine", "config.xml")} {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) && (name == "config.xml" || engineDir == nil) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || isReparsePoint(info) {
			return nil, errUnsafeUninstall
		}
		const maxConfig = 16 << 20
		if info.Size() > maxConfig {
			return nil, errUnsafeUninstall
		}
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(file, maxConfig+1))
		_ = file.Close()
		var cfg struct {
			XMLName xml.Name `xml:"configuration"`
			Version int      `xml:"version,attr"`
			Folders []struct {
				Path string `xml:"path,attr"`
			} `xml:"folder"`
		}
		decoder := xml.NewDecoder(bytes.NewReader(data))
		if err != nil || len(data) > maxConfig || decoder.Decode(&cfg) != nil || cfg.Version < 1 {
			return nil, errUnsafeUninstall
		}
		for {
			token, err := decoder.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			switch value := token.(type) {
			case xml.Comment, xml.ProcInst:
				continue
			case xml.CharData:
				if strings.TrimSpace(string(value)) == "" {
					continue
				}
			}
			return nil, errUnsafeUninstall
		}
		for _, item := range cfg.Folders {
			paths = append(paths, item.Path)
		}
	}
	return paths, nil
}

func isReparsePoint(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
