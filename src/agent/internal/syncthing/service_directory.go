package syncthing

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// PrepareServiceDirectory creates a single directory inside the dedicated file volume.
func PrepareServiceDirectory(spaces, name string) (string, error) {
	if name == "" || strings.HasPrefix(name, ".") || strings.TrimSpace(name) != name ||
		strings.ContainsAny(name, "/\\") || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("请填写空间卷中的普通目录名。")
	}
	root, err := os.OpenRoot(spaces)
	if err != nil {
		return "", errors.New("空间卷不可用。")
	}
	defer root.Close()
	if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", errors.New("无法创建空间目录。")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return "", errors.New("空间目录必须是文件卷中的普通目录。")
	}
	return filepath.Join(spaces, name), nil
}
