package syncthing

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// ConfigureNASStorage is called once before serving. An inaccessible mount leaves the default storage usable.
func (m *Manager) ConfigureNASStorage(path string) error {
	path = filepath.Clean(path)
	if m.spaceRoot == "" || !filepath.IsAbs(path) || filepath.Dir(path) == path || overlap(path, m.spaceRoot) || overlap(path, m.root) {
		return errors.New("NAS 存储位置必须与默认卷及应用状态目录分开。")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return errors.New("NAS 存储位置不可用，请检查目录挂载。")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errors.New("NAS 存储位置必须是目录。")
	}
	m.nasSpaceRoot = path
	return nil
}

// ServiceStorageRoot returns the configured root containing an existing space path.
func (m *Manager) ServiceStorageRoot(path string) string {
	for _, root := range []string{m.spaceRoot, m.nasSpaceRoot} {
		if root != "" && path != root && containsDir(root, path) {
			return root
		}
	}
	return ""
}

func (m *Manager) PrepareServiceSpace(storage, name string) (string, error) {
	root := m.spaceRoot
	switch storage {
	case "", "default":
	case "nas":
		root = m.nasSpaceRoot
	default:
		return "", errors.New("请选择已配置的存储位置。")
	}
	if root == "" {
		return "", errors.New("所选存储位置不可用，请检查目录挂载。")
	}
	return PrepareServiceDirectory(root, name)
}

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
		return "", errors.New("无法创建空间目录，请检查存储位置的写入权限。")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return "", errors.New("空间目录必须是文件卷中的普通目录。")
	}
	return filepath.Join(spaces, name), nil
}
