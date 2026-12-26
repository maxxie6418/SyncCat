package syncthing

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"tailscale.com/atomicfile"
)

// Only this node's managed state stores the paths. Never include them in a
// snapshot, since Web clients may have different file access for each space.
type focusRecord struct {
	Root  string
	Paths []string
}
type focusIndex map[string]focusRecord

func (m *Manager) readFocus() (focusIndex, error) {
	index := make(focusIndex)
	data, err := os.ReadFile(filepath.Join(m.root, "focus.json"))
	if errors.Is(err, os.ErrNotExist) {
		return index, nil
	}
	if err != nil || json.Unmarshal(data, &index) != nil || index == nil {
		return nil, errors.New("无法读取本机关注目录。")
	}
	return index, nil
}

func (m *Manager) saveFocus(index focusIndex) error {
	data, err := json.Marshal(index)
	if err != nil || atomicfile.WriteFile(filepath.Join(m.root, "focus.json"), data, 0600) != nil {
		return errors.New("无法保存本机关注目录。")
	}
	return nil
}

func (m *Manager) forgetFocus(id string) error {
	index, err := m.readFocus()
	if err != nil {
		return err
	}
	if _, ok := index[id]; !ok {
		return nil
	}
	delete(index, id)
	return m.saveFocus(index)
}

func (m *Manager) focusDir(space Space, sub string) bool {
	if sub == "" {
		resolved, err := m.allowedDir(space.Path)
		return err == nil && containsDir(space.Path, resolved) && containsDir(resolved, space.Path)
	}
	if !visibleName(sub) || m.validateScanPath(space, sub) != nil {
		return false
	}
	info, err := os.Lstat(filepath.Join(space.Path, filepath.FromSlash(sub)))
	return err == nil && info.IsDir()
}

func (m *Manager) focus(space Space, q NativeRequest) (any, error) {
	index, err := m.readFocus()
	if err != nil {
		return nil, err
	}
	entry := index[space.ID]
	if entry.Root != space.Path {
		entry = focusRecord{Root: space.Path}
	}
	pos := slices.Index(entry.Paths, q.Path)
	switch q.Kind {
	case "focus":
		return map[string]any{"paths": append([]string{}, entry.Paths...)}, nil
	case "focus_remove":
		if pos < 0 {
			return true, nil
		}
		entry.Paths = slices.Delete(entry.Paths, pos, pos+1)
	case "focus_add", "focus_scan":
		if !m.focusDir(space, q.Path) {
			return nil, errors.New("关注目录不存在或无法访问，请重新选择。")
		}
		if q.Kind == "focus_scan" {
			if pos < 0 || space.Paused {
				return nil, errNative
			}
			return true, m.queuePath(space.ID, q.Path)
		}
		if pos >= 0 {
			return true, nil
		}
		if len(entry.Paths) >= 64 {
			return nil, errors.New("每个空间最多关注 64 个目录。")
		}
		entry.Paths = append(entry.Paths, q.Path)
		slices.Sort(entry.Paths)
	default:
		return nil, errNative
	}
	if len(entry.Paths) == 0 {
		delete(index, space.ID)
	} else {
		index[space.ID] = entry
	}
	return true, m.saveFocus(index)
}
