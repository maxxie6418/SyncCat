// Package sharing implements the two opt-in external access modes. It never
// serves the admin mux or accepts a filesystem root from a remote request.
package sharing

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrDenied   = errors.New("没有访问权限或授权已失效。")
	ErrPath     = errors.New("目录或文件不可用，请重新选择。")
	ErrWaiting  = errors.New("等待文件同步到服务节点。")
	ErrChanged  = errors.New("目标已变化，请刷新后重新确认。")
	ErrQuota    = errors.New("AI 区容量不足，请删除文件或由管理员调整上限。")
	ErrStore    = errors.New("暂时无法保存，请检查服务节点存储。")
	ErrBusy     = errors.New("提交中的文件较多，请稍后重试。")
	ErrInput    = errors.New("请检查输入内容。")
	ErrConflict = errors.New("文件版本有变化，已保留原有内容。")
	ErrVerify   = errors.New("请先验证服务节点管理员身份。")
)

// Use a single, portable spelling across HTTP, the NAS and Explorer. Never
// clean an unsafe user path into a different, authorized one.
func ValidPath(name string) bool {
	if name == "." || len(name) > 4096 || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:*?\"<>|") || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if len(part) > 255 || part[0] == '.' || strings.HasPrefix(part, "~$") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		base, _, _ := strings.Cut(strings.ToUpper(part), ".")
		base = strings.TrimSpace(base)
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && utf8.RuneCountInString(base) == 4 && strings.ContainsAny(base[3:], "0123456789¹²³") {
			return false
		}
		switch strings.ToLower(part) {
		case "desktop.ini", "thumbs.db", "syncthing.scrap", "~syncthing~":
			return false
		}
	}
	return true
}

type Target struct {
	Path     string `json:"path"`
	Identity string `json:"identity,omitempty"`
	Expected string `json:"expected,omitempty"`
}

type Entry struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory,omitempty"`
	Size      int64  `json:"size"`
	Modified  int64  `json:"modified"`
	Version   string `json:"version,omitempty"`
	Deleted   int64  `json:"deleted,omitempty"`
}

func directory(base *os.Root, name string) (*os.Root, error) {
	if name != "" && !ValidPath(name) {
		return nil, ErrPath
	}
	current, err := base.OpenRoot(".")
	if err != nil {
		return nil, ErrPath
	}
	if name == "" {
		return current, nil
	}
	for part := range strings.SplitSeq(name, "/") {
		info, e := current.Lstat(part)
		if e != nil || !info.IsDir() {
			current.Close()
			if errors.Is(e, fs.ErrNotExist) {
				return nil, ErrWaiting
			}
			return nil, ErrPath
		}
		next, e := current.OpenRoot(part)
		current.Close()
		if e != nil {
			return nil, ErrPath
		}
		opened, e := next.Stat(".")
		if e != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, ErrPath
		}
		current = next
	}
	return current, nil
}

func regular(base *os.Root, name string) (*os.File, fs.FileInfo, error) {
	if !ValidPath(name) {
		return nil, nil, ErrPath
	}
	dir, leaf := path.Split(name)
	root, err := directory(base, strings.TrimSuffix(dir, "/"))
	if err != nil {
		return nil, nil, ErrPath
	}
	defer root.Close()
	before, err := root.Lstat(leaf)
	if err != nil || !before.Mode().IsRegular() {
		return nil, nil, ErrPath
	}
	f, err := safeRead(root, leaf)
	if err != nil {
		return nil, nil, ErrPath
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(before, st) || !st.Mode().IsRegular() || !singleLink(f, st) {
		f.Close()
		return nil, nil, ErrPath
	}
	return f, st, nil
}

// Listing is always relative to an already opened and pinned grant root.
func list(root *os.Root, rel string, dirsOnly bool) ([]Entry, error) {
	d, err := directory(root, rel)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	f, err := d.Open(".")
	if err != nil {
		return nil, ErrPath
	}
	defer f.Close()
	all, err := f.ReadDir(-1)
	if err != nil {
		return nil, ErrPath
	}
	entries := []Entry{}
	for _, item := range all {
		name := item.Name()
		if !ValidPath(name) || item.Type()&os.ModeSymlink != 0 || dirsOnly && !item.IsDir() {
			continue
		}
		info, err := d.Lstat(name)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				continue
			}
			file, st, e := regular(d, name)
			if e != nil {
				continue
			}
			file.Close()
			info = st
		}
		entries = append(entries, Entry{Path: path.Join(rel, name), Directory: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UnixMilli()})
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.Directory != b.Directory {
			if a.Directory {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return entries, nil
}

func pin(root *os.Root, name string) (Target, error) {
	if !ValidPath(name) {
		return Target{}, ErrPath
	}
	d, e := directory(root, name)
	if e != nil {
		return Target{}, e
	}
	defer d.Close()
	id, e := identity(d)
	if e != nil || id == "" {
		return Target{}, ErrPath
	}
	return Target{Path: name, Identity: id}, nil
}

func pinned(root *os.Root, target Target) (*os.Root, error) {
	if !ValidPath(target.Path) || target.Identity == "" {
		return nil, ErrDenied
	}
	d, err := directory(root, target.Path)
	if err != nil {
		return nil, ErrChanged
	}
	id, err := identity(d)
	if err != nil || id != target.Identity {
		d.Close()
		return nil, ErrChanged
	}
	return d, nil
}

// Client-side directory pickers carry an opaque identity receipt alongside
// the displayed name. A delayed save must not grant a replacement folder.
func (t Target) proof(space string) string {
	return digest(space + "\x00" + t.Path + "\x00" + t.Identity)
}
func DirectoryView(root *os.Root, space, rel string) (View, error) {
	out := View{Space: space}
	if rel != "" {
		target, e := pin(root, rel)
		if e != nil {
			return View{}, e
		}
		out.Selected = target.proof(space)
	}
	entries, e := list(root, rel, true)
	if e != nil {
		return View{}, e
	}
	if rel != "" && !MatchesDirectory(root, space, rel, out.Selected) {
		return View{}, ErrChanged
	}
	out.Entries = entries
	return out, nil
}
func MatchesDirectory(root *os.Root, space, rel, value string) bool {
	target, e := pin(root, rel)
	return e == nil && value == target.proof(space)
}
