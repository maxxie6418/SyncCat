package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

var programFiles = []string{
	"synccat-agent.exe", "syncthing.exe", "synccat-updater.exe",
	"rclone.exe", "rclone-LICENSE.txt",
	"syncthing-notices/LICENSE.txt", "syncthing-notices/AUTHORS.txt",
	"syncthing-notices/README.txt", "syncthing-notices/SOURCE.txt",
	"SyncCat.exe",
}

func unpackPortable(file, target string) error {
	archive, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer archive.Close()
	allowed := make(map[string]string)
	for _, name := range programFiles {
		allowed[strings.ToLower(name)] = name
	}
	if err := os.Mkdir(filepath.Join(target, "syncthing-notices"), 0700); err != nil {
		return err
	}
	var size uint64
	for _, item := range archive.File {
		key := strings.ToLower(item.Name)
		if key == "syncthing-notices/" && item.Mode().IsDir() {
			continue
		}
		name := allowed[key]
		if name == "" || !item.Mode().IsRegular() || item.UncompressedSize64 > maxPackage-size {
			return errors.New("便携更新包包含无效文件")
		}
		size += item.UncompressedSize64
		if err := unpackEntry(item, filepath.Join(target, name)); err != nil {
			return err
		}
		delete(allowed, key)
	}
	if len(allowed) != 0 {
		return errors.New("便携更新包缺少程序文件")
	}
	return nil
}

func unpackEntry(entry *zip.File, target string) error {
	reader, err := entry.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	count, copyErr := io.Copy(file, io.LimitReader(reader, int64(entry.UncompressedSize64)+1))
	if copyErr == nil && count != int64(entry.UncompressedSize64) {
		copyErr = errors.New("便携更新包文件大小异常")
	}
	return errors.Join(copyErr, file.Close())
}

func launch(app string) error {
	cmd := exec.Command(app)
	cmd.Dir = filepath.Dir(app)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func installPortable(pkg, app string) (result error) {
	root := filepath.Dir(app)
	work, err := os.MkdirTemp(root, ".synccat-update-")
	if err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(work)
		}
	}()
	staged, backup := filepath.Join(work, "new"), filepath.Join(work, "old")
	for _, dir := range []string{staged, backup} {
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
	}
	if err := unpackPortable(pkg, staged); err != nil {
		return err
	}
	noticeDir := filepath.Join(root, "syncthing-notices")
	if err := os.Mkdir(noticeDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(noticeDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Syncthing 声明目录不可替换")
	}
	if err := os.Mkdir(filepath.Join(backup, "syncthing-notices"), 0700); err != nil {
		return err
	}

	type movedFile struct {
		name      string
		hadOld    bool
		installed bool
	}
	moves := make([]movedFile, 0, len(programFiles))
	defer func() {
		if result == nil {
			return
		}
		for i := len(moves) - 1; i >= 0; i-- {
			move := moves[i]
			dst := filepath.Join(root, move.name)
			var err error
			if move.installed {
				err = os.Rename(dst, filepath.Join(staged, move.name))
			}
			if err == nil && move.hadOld {
				err = os.Rename(filepath.Join(backup, move.name), dst)
			}
			if err != nil {
				keepBackup = true
				result = errors.Join(result, fmt.Errorf("旧版程序备份位于 %s", backup), err)
			}
		}
	}()
	for _, name := range programFiles {
		dst := filepath.Join(root, name)
		err := os.Rename(dst, filepath.Join(backup, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		moves = append(moves, movedFile{name: name, hadOld: err == nil})
		if err := os.Rename(filepath.Join(staged, name), dst); err != nil {
			return err
		}
		moves[len(moves)-1].installed = true
	}
	return launch(app)
}

func runInstaller(pkg, app string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, pkg)
	cmd.Dir = filepath.Dir(pkg)
	// NSIS parses /D as the unquoted remainder of the command line.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: windows.EscapeArg(pkg) + " /S /UPDATE /D=" + filepath.Dir(app)}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("安装程序未完成，请使用下载的安装包重试：%w", err)
	}
	return nil
}

func apply(folder, version, kind, app string, pid uint32, updates *json.Encoder) error {
	if !strings.EqualFold(filepath.Base(app), "SyncCat.exe") {
		return errors.New("当前程序位置不支持自动更新")
	}
	pkg, err := verifyPackage(folder, version, kind)
	if err != nil {
		return err
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return errors.New("无法等待当前程序安全退出")
	}
	defer windows.CloseHandle(parent)
	result := filepath.Join(filepath.Dir(folder), "result.json")
	if err := updates.Encode(output{Ready: true}); err != nil {
		return err
	}
	if event, err := windows.WaitForSingleObject(parent, 90_000); err != nil || event != windows.WAIT_OBJECT_0 {
		return errors.New("当前程序未安全退出，更新已取消")
	}

	if kind == "installer" {
		err = runInstaller(pkg, app)
	} else {
		err = installPortable(pkg, app)
	}
	if err != nil {
		raw, _ := json.Marshal(output{Version: version, Error: err.Error()})
		_ = os.WriteFile(result, raw, 0600)
	}
	// The portable transaction already starts the new executable on success.
	if kind == "installer" || err != nil {
		if launchErr := launch(app); launchErr != nil {
			return errors.Join(err, launchErr)
		}
	}
	if err == nil {
		_ = os.Remove(pkg)
		_ = os.Remove(filepath.Join(folder, manifestName))
		_ = os.Remove(folder)
	}
	return err
}
