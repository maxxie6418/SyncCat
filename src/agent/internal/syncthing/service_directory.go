package syncthing

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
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

func (m *Manager) PrepareServiceSpace(ctx context.Context, storage, name string) (string, error) {
	root := m.spaceRoot
	switch storage {
	case "", "default":
	case "nas":
		if m.nasSpaceRoot == "" {
			return "", errors.New("NAS 存储位置不可用。")
		}
		folders, err := m.spaces(ctx, false)
		if err != nil {
			return "", err
		}
		return m.prepareNAS(name, folders)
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

// Only directory names are exposed here. File access stays behind the space ACL.
type NASListing struct {
	Names      []string `json:"names"`
	Selectable bool     `json:"selectable"`
}

func validNASPath(rel string) bool {
	if !fs.ValidPath(rel) || len(rel) > 4096 || strings.ContainsAny(rel, "\\:") || strings.ContainsFunc(rel, unicode.IsControl) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || len(part) > 255 {
			return false
		}
	}
	return true
}

func nasAccess(path string, folders []Space) (browse, selectable bool) {
	selectable = true
	for _, f := range folders {
		if containsDir(f.Path, path) {
			return false, false
		}
		if containsDir(path, f.Path) {
			selectable = false
		}
	}
	return true, selectable
}

var errNAS = errors.New("目录不可用，请检查挂载、目录权限或是否与已有空间重叠。")

// Pin each parent while walking. Reject links, including replacements between stat and open.
func (m *Manager) openNAS(rel string) (*os.Root, error) {
	if m.nasSpaceRoot == "" || (rel != "" && !validNASPath(rel)) {
		return nil, errNAS
	}
	root, err := os.OpenRoot(m.nasSpaceRoot)
	if err != nil {
		return nil, errNAS
	}
	if rel == "" {
		return root, nil
	}
	for _, part := range strings.Split(rel, "/") {
		info, err := root.Lstat(part)
		if err != nil || !info.IsDir() {
			root.Close()
			return nil, errNAS
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, errNAS
		}
		actual, err := next.Stat(".")
		if err != nil || !os.SameFile(info, actual) {
			next.Close()
			return nil, errNAS
		}
		root = next
	}
	return root, nil
}

func (m *Manager) NASDirectories(ctx context.Context, rel, create string) (NASListing, error) {
	if m.nasSpaceRoot == "" {
		return NASListing{}, errNAS
	}
	folders, err := m.spaces(ctx, false)
	if err != nil {
		return NASListing{}, err
	}
	return m.nasDirectories(rel, create, folders)
}

func (m *Manager) nasDirectories(rel, create string, folders []Space) (NASListing, error) {
	var result NASListing
	path := filepath.Join(m.nasSpaceRoot, rel)
	browse, selectable := nasAccess(path, folders)
	if !browse {
		return result, errNAS
	}
	root, err := m.openNAS(rel)
	if err != nil {
		return result, err
	}
	defer root.Close()
	if create != "" {
		if strings.Contains(create, "/") || !validNASPath(create) || len(rel)+1+len(create) > 4096 {
			return result, errors.New("请输入单个有效的文件夹名。")
		}
		if _, ok := nasAccess(filepath.Join(path, create), folders); !ok {
			return result, errNAS
		}
		if err := root.Mkdir(create, 0700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return result, errors.New("该名称已存在。")
			}
			return result, errors.New("无法新建文件夹，请检查 NAS 写入权限。")
		}
	}
	dir, err := root.Open(".")
	if err != nil {
		return result, errNAS
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return result, errNAS
	}
	result.Names = []string{}
	for _, entry := range entries {
		if !entry.IsDir() || !validNASPath(entry.Name()) {
			continue
		}
		if ok, _ := nasAccess(filepath.Join(path, entry.Name()), folders); ok {
			result.Names = append(result.Names, entry.Name())
		}
	}
	sort.Strings(result.Names)
	result.Selectable = rel != "" && selectable
	return result, nil
}

func (m *Manager) prepareNAS(rel string, folders []Space) (string, error) {
	if !validNASPath(rel) || m.nasSpaceRoot == "" {
		return "", errNAS
	}
	path := filepath.Join(m.nasSpaceRoot, rel)
	if _, ok := nasAccess(path, folders); !ok {
		return "", errNAS
	}
	// Preserve single-name creation for older clients. A nested selection must still exist.
	if !strings.Contains(rel, "/") {
		return PrepareServiceDirectory(m.nasSpaceRoot, rel)
	}
	root, err := m.openNAS(rel)
	if err != nil {
		return "", err
	}
	root.Close()
	return path, nil
}

// DescribeStorage translates only the authenticated Web response. Engine paths stay internal.
func (m *Manager) DescribeStorage(snapshot *Snapshot) {
	for i := range snapshot.Spaces {
		space := &snapshot.Spaces[i]
		root := m.ServiceStorageRoot(space.Path)
		rel, err := filepath.Rel(root, space.Path)
		if root == "" || err != nil || !filepath.IsLocal(rel) || rel == "." {
			space.Path = filepath.Base(space.Path)
			continue
		}
		space.ContainerPath = space.Path
		host := snapshot.VolumeHostRoot
		space.Storage = "default"
		if root == m.nasSpaceRoot {
			host = snapshot.NASHostRoot
			space.Storage = "nas"
		}
		if host != "" {
			space.Path = filepath.Join(host, rel)
		}
	}
}
