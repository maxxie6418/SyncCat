package syncthing

import (
	"context"
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type NativeRequest struct {
	Revert  *RevertRequest  `json:"revert,omitempty"`
	Network *NetworkRequest `json:"network,omitempty"`
	Kind    string          `json:"kind"`
	Space   string          `json:"space"`
	Device  string          `json:"device"`
	Path    string          `json:"path"`
	Page    int             `json:"page"`
	Change  *PolicyChange   `json:"change"`
}
type PolicyChange struct {
	Key      string `json:"key"`
	Previous string `json:"previous"`
	Value    string `json:"value"`
}

func (q NativeRequest) Write() bool {
	return q.Revert != nil || q.Network != nil || q.Kind == "priority" || q.Change != nil ||
		q.Kind == "priority_begin" || q.Kind == "priority_cancel" || q.Kind == "focus_add" || q.Kind == "focus_remove" || q.Kind == "focus_scan"
}

type nativeItem struct {
	Path      string `json:"path"`
	Detail    string `json:"detail,omitempty"`
	Directory bool   `json:"directory,omitempty"`
	Size      int64  `json:"size,omitempty"`
}
type NativePage struct {
	ReadOnly bool         `json:"readOnly,omitempty"`
	Items    []nativeItem `json:"items"`
	More     bool         `json:"more"`
	Filtered bool         `json:"filtered"`
}

var errNative = errors.New("该操作不可用，请刷新后检查空间、设备与参数。")

func visibleName(name string) bool {
	if !eligiblePath(name) || len(name) > 4096 || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 {
			return false
		}
	}
	return true
}

// Native commands use a fixed operation list. No engine URLs, raw errors or
// unfiltered configuration objects cross either client boundary.
func (m *Manager) Native(ctx context.Context, q *NativeRequest) (any, error) {
	if q == nil || q.Page < 0 || q.Page > 10000 {
		return nil, errNative
	}
	if q.Network != nil && (q.Kind != "network" || q.Space != "" || q.Device != "" || q.Change != nil) {
		return nil, errNative
	}
	if q.Revert != nil && q.Kind != "revert" {
		return nil, errNative
	}
	if q.Kind == "peer" {
		id, e := m.DeviceID(q.Device)
		if e != nil || id != q.Device || q.Space != "" {
			return nil, errNative
		}
		return m.peerInfo(ctx, id, q.Change)
	}
	if q.Kind == "network" && q.Change == nil {
		if err := m.prepareNetwork(ctx); err != nil {
			return nil, err
		}
		return m.discoveryRelay(ctx, q.Network)
	}
	if q.Space == "" || q.Kind != "policy" && q.Change != nil {
		return nil, errNative
	}
	space, err := m.find(ctx, q.Space)
	if err != nil || space.MarkerName == pendingMarker || space.Mode == "receiveencrypted" {
		return nil, errNative
	}
	switch q.Kind {
	case "priority_begin", "priority_cancel":
		return m.requestPriority(ctx, space.ID, q.Kind == "priority_cancel")
	case "focus", "focus_add", "focus_remove", "focus_scan":
		return m.focus(space, *q)
	}
	if q.Kind == "policy" {
		return m.folderPolicy(ctx, space, q.Change)
	}
	if q.Kind == "stats" {
		return m.folderStats(ctx, q.Space)
	}
	if space.Paused {
		return nil, errors.New("请先恢复同步空间。")
	}
	if q.Kind == "revert" {
		return m.revert(ctx, space, q.Revert)
	}
	if q.Kind == "priority" {
		if !visibleName(q.Path) || space.Mode == "sendonly" {
			return nil, errNative
		}
		need, err := m.need(ctx, q.Space)
		if err != nil {
			return nil, err
		}
		for _, file := range need.tasks(q.Space, true) {
			if file.Path == q.Path && file.Reason == "queued" {
				query := url.Values{"folder": {q.Space}, "file": {q.Path}}
				return struct{}{}, m.rest(ctx, "POST", "db/prio?"+query.Encode(), nil, nil)
			}
		}
		return nil, errors.New("文件已离开本机等待队列，请刷新。")
	}
	return m.nativePage(ctx, space, *q)
}

const nativePageSize = 50

func (api engineAPI) nativePage(ctx context.Context, space Space, q NativeRequest) (NativePage, error) {
	page := NativePage{Items: []nativeItem{}}
	args := url.Values{"folder": {space.ID}, "perpage": {"50"}, "page": {strconv.Itoa(q.Page + 1)}}
	add := func(item nativeItem) {
		if !visibleName(item.Path) {
			page.Filtered = true
			return
		}
		page.Items = append(page.Items, item)
	}
	switch q.Kind {
	case "errors":
		return api.fileErrorPage(ctx, space.ID, q.Page)
	case "changes":
		if space.Mode != "receiveonly" {
			return page, errNative
		}
		var result struct{ Files []neededFile }
		if err := api.rest(ctx, "GET", "db/localchanged?"+args.Encode(), nil, &result); err != nil {
			return page, err
		}
		page.More = len(result.Files) >= nativePageSize
		for _, e := range result.Files {
			if len(page.Items) >= nativePageSize {
				break
			}
			reason := "本地新增或修改"
			if e.Deleted {
				reason = "本地删除"
			}
			add(nativeItem{Path: filepath.ToSlash(e.Name), Detail: reason})
		}
	case "browse":
		if q.Path != "" && !visibleName(q.Path) {
			return page, errNative
		}
		args = url.Values{"folder": {space.ID}, "levels": {"0"}}
		if q.Path != "" {
			args.Set("prefix", q.Path+"/")
		}
		var entries []struct {
			Name, Type string
			Size       int64
		}
		if err := api.rest(ctx, "GET", "db/browse?"+args.Encode(), nil, &entries); err != nil {
			return page, err
		}
		start := min(q.Page*nativePageSize, len(entries))
		end := min(start+nativePageSize, len(entries))
		page.More = end < len(entries)
		for _, e := range entries[start:end] {
			if !visibleName(e.Name) || strings.Contains(e.Name, "/") || e.Type != "FILE_INFO_TYPE_DIRECTORY" && e.Type != "FILE_INFO_TYPE_FILE" {
				page.Filtered = true
				continue
			}
			add(nativeItem{Path: path.Join(q.Path, e.Name), Directory: e.Type == "FILE_INFO_TYPE_DIRECTORY", Size: e.Size})
		}
	default:
		return page, errNative
	}
	return page, nil
}

// Count visible failures before paginating. Otherwise a group of interrupted
// downloads can push the only actionable error behind several empty pages.
func (api engineAPI) fileErrorPage(ctx context.Context, folder string, index int) (NativePage, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	const batch = 512
	args := url.Values{"folder": {folder}, "perpage": {strconv.Itoa(batch)}}
	page := NativePage{Items: []nativeItem{}}
	skip := index * nativePageSize
	for n := 1; ; n++ {
		args.Set("page", strconv.Itoa(n))
		var result struct {
			Errors []struct{ Path, Error string }
		}
		if err := api.rest(ctx, "GET", "folder/errors?"+args.Encode(), nil, &result); err != nil {
			return NativePage{}, err
		}
		for _, entry := range result.Errors {
			name := filepath.ToSlash(entry.Path)
			if !visibleName(name) {
				page.Filtered = true
				continue
			}
			if strings.TrimSpace(entry.Error) == "" || waitingForSource(entry.Error) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			if len(page.Items) == nativePageSize {
				page.More = true
				return page, nil
			}
			page.Items = append(page.Items, nativeItem{Path: name, Detail: errorCategory(entry.Error)})
		}
		if len(result.Errors) < batch {
			return page, nil
		}
	}
}

func errorCategory(reason string) string {
	msg := strings.ToLower(reason)
	switch {
	case strings.Contains(msg, "denied"), strings.Contains(msg, "permission"):
		return "权限不足，请检查读写权限"
	case strings.Contains(msg, "space left"), strings.Contains(msg, "disk full"), strings.Contains(msg, "insufficient space"):
		return "磁盘空间不足，请检查剩余容量"
	case strings.Contains(msg, "no such file"), strings.Contains(msg, "cannot find"):
		return "路径不存在，请检查移动或删除记录"
	case strings.Contains(msg, "being used"), strings.Contains(msg, "locked"):
		return "文件被占用，请关闭相关程序"
	case strings.Contains(msg, "hash"):
		return "文件校验失败，请检查文件是否仍在变化"
	default:
		return "扫描或接收失败，请检查文件后重试"
	}
}

func (api engineAPI) folderStats(ctx context.Context, id string) (any, error) {
	var stats map[string]struct {
		LastScan time.Time
		LastFile struct {
			Filename string
			At       time.Time
			Deleted  bool
		}
	}
	if err := api.rest(ctx, "GET", "stats/folder", nil, &stats); err != nil {
		return nil, err
	}
	s := stats[id]
	out := map[string]any{}
	if s.LastScan.Unix() > 0 {
		out["lastScan"] = s.LastScan
	}
	if name := filepath.ToSlash(s.LastFile.Filename); visibleName(name) && s.LastFile.At.Unix() > 0 {
		out["lastFile"] = name
		out["at"] = s.LastFile.At
		out["deleted"] = s.LastFile.Deleted
	}
	return out, nil
}
