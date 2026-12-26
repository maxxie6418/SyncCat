package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/mod/semver"
	"synccat/agent/internal/updatefeed"
)

func openOffline(path string, limit int64) (*os.File, error) {
	badFile := errors.New("无法读取离线更新文件，请确认文件类型、大小和权限")
	if !filepath.IsAbs(path) {
		return nil, badFile
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, badFile
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, badFile
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, badFile
	}
	return f, nil
}

func importDesktop(dir, kind, current, manifestPath, packagePath string) (string, error) {
	if filepath.Base(manifestPath) != manifestName {
		return "", errors.New("请选择 synccat-update.json 签名清单")
	}
	f, err := openOffline(manifestPath, updatefeed.MaxManifest)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(f, updatefeed.MaxManifest+1))
	f.Close()
	if err != nil {
		return "", errors.New("无法读取离线更新清单")
	}
	pkg, err := openOffline(packagePath, maxPackage)
	if err != nil {
		return "", err
	}
	defer pkg.Close()
	return stageOffline(dir, kind, current, raw, filepath.Base(packagePath), pkg)
}

// The caller owns a new private staging directory. Never turn a user-supplied
// filename into a destination. A failed copy must not leave an installable pair.
func stageOffline(dir, kind, current string, raw []byte, name string, in io.Reader) (string, error) {
	data, err := releaseFeed("").VerifyLatestManifest(raw)
	if err != nil {
		return "", err
	}
	if !updatefeed.ValidVersion(current) || semver.Compare(data.Version, current) <= 0 {
		return "", errors.New("离线更新版本必须高于当前版本")
	}
	pkg := data.PackageFor(kind)
	if pkg.Name == "" || name != pkg.Name {
		return "", errors.New("离线包与签名清单或当前安装类型不匹配，请使用发布时的原文件名")
	}
	dest := filepath.Join(dir, pkg.Name)
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", errors.New("无法创建离线更新文件，请检查暂存空间或权限")
	}
	copyErr := verifiedCopy(f, in, pkg)
	if closeErr := f.Close(); copyErr != nil || closeErr != nil {
		os.Remove(dest)
		if errors.Is(copyErr, errPackageMismatch) {
			return "", errPackageMismatch
		}
		return "", errors.New("离线更新包读写失败，请检查文件、可用空间与连接")
	}
	target := filepath.Join(dir, manifestName)
	m, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_, writeErr := m.Write(raw)
		if errors.Join(writeErr, m.Close()) == nil {
			return data.Version, nil
		}
		os.Remove(target)
	}
	os.Remove(dest)
	return "", errors.New("无法暂存签名清单，请检查可用空间和权限")
}
