package syncthing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Sending a RevertRequest always requires the privileged native/apply route.
type RevertRequest struct {
	Revision   string `json:"revision"`
	Confirm    string `json:"confirm"`
	SkipBackup bool   `json:"skipBackup"`
	AcceptLoss bool   `json:"acceptLoss"`
}

type revertStatus struct {
	State, Error, Invalid  string
	Errors, NeedTotalItems int
	ReceiveOnlyTotalItems  *int
	Sequence               int64
	RemoteSequence         map[string]int64
}
type revertFile struct {
	Name, Type, BlocksHash                string
	Deleted, Invalid, Ignored, MustRescan bool
	Size, Sequence, LocalFlags            int64
	Modified                              time.Time
	Version                               []string
}
type revertItem struct {
	Path      string `json:"path"`
	Action    string `json:"action"`
	Directory bool   `json:"directory"`
}

var (
	errRevertScope  = errors.New("无法核对完整差异。请检查隐藏文件、链接、扫描状态或正在发生的改动，然后重新预览。")
	errRevertBackup = errors.New("撤销前备份未完成，已停止。请检查应用数据目录的可用空间及权限。")
	errRevertStale  = errors.New("空间或差异已变化，未执行撤销，请重新预览。")
)

func (m *Manager) revertStatus(ctx context.Context, id string) (revertStatus, error) {
	var st revertStatus
	if m.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(id), nil, &st) != nil || st.ReceiveOnlyTotalItems == nil || *st.ReceiveOnlyTotalItems < 0 {
		return st, errRevertScope
	}
	return st, nil
}

func (s revertStatus) ready() bool {
	return s.State == "idle" && s.Error == "" && s.Errors == 0 && s.Invalid == "" && s.NeedTotalItems == 0
}

// Syncthing protocol.FlagLocalReceiveOnly marks a device-local divergence.
const flagLocalReceiveOnly = 1 << 3

func revertKind(local, global *revertFile) (string, error) {
	if local == nil || global == nil || local.Name != global.Name || local.Ignored || global.Ignored || local.MustRescan || global.MustRescan || local.LocalFlags&flagLocalReceiveOnly == 0 {
		return "", errRevertScope
	}
	if local.Type != "FILE_INFO_TYPE_FILE" && local.Type != "FILE_INFO_TYPE_DIRECTORY" {
		return "", errRevertScope
	}
	if global.Invalid && global.LocalFlags&flagLocalReceiveOnly == 0 {
		return "", errRevertScope
	}
	if local.Deleted {
		if global.Invalid || global.Deleted || local.Type != global.Type {
			return "", errRevertScope
		}
		return "恢复", nil
	}
	if global.Deleted || global.Invalid {
		return "删除", nil
	}
	if global.Type != local.Type {
		return "", errRevertScope
	}
	return "覆盖", nil
}

// A local receive-only addition may appear as its own invalid global version.
// Never infer "added" from the absence of a previous hash alone.
func (m *Manager) revertPlan(ctx context.Context, sp Space, src, dst *os.Root) (map[string]any, error) {
	st, e := m.revertStatus(ctx, sp.ID)
	if e != nil || !st.ready() {
		return nil, errRevertScope
	}
	total := *st.ReceiveOnlyTotalItems
	var size int64
	rows := []revertItem{}
	seen := map[string]os.FileInfo{}
	digest := sha256.New()
	encode := json.NewEncoder(digest)
	encode.Encode([]string{sp.ID, sp.Path, sp.Mode})
	encode.Encode(st)
	for page := 1; len(rows) < total; page++ {
		args := url.Values{"folder": {sp.ID}, "page": {fmt.Sprint(page)}, "perpage": {"256"}}
		var result struct{ Files []revertFile }
		if m.rest(ctx, "GET", "db/localchanged?"+args.Encode(), nil, &result) != nil || len(result.Files) == 0 || len(result.Files) > total-len(rows) {
			return nil, errRevertScope
		}
		for _, entry := range result.Files {
			name := filepath.ToSlash(entry.Name)
			if _, duplicate := seen[name]; duplicate || !visibleName(name) {
				return nil, errRevertScope
			}

			var info struct{ Local, Global *revertFile }
			args := url.Values{"folder": {sp.ID}, "file": {name}}
			if m.rest(ctx, "GET", "db/file?"+args.Encode(), nil, &info) != nil {
				return nil, errRevertScope
			}
			action, e := revertKind(info.Local, info.Global)
			if e != nil || info.Local.Name != entry.Name || info.Local.Sequence != entry.Sequence || info.Local.Deleted != entry.Deleted || info.Local.Type != entry.Type {
				return nil, errRevertScope
			}
			encode.Encode(info)
			dir := entry.Type == "FILE_INFO_TYPE_DIRECTORY"
			stat, err := revertDiskState(src, name, entry.Deleted)
			if err != nil {
				return nil, err
			}
			seen[name] = stat
			if err := protectRevertItem(ctx, src, dst, name, info.Local, stat, digest); err != nil {
				return nil, err
			}
			if !entry.Deleted && !dir {
				size += info.Local.Size
			}
			rows = append(rows, revertItem{name, action, dir})
		}
	}
	// Recheck the entire set: an early file can change while a later one is copied.
	if err := verifyRevertDisk(ctx, src, seen); err != nil {
		return nil, err
	}
	after, e := m.revertStatus(ctx, sp.ID)
	if e != nil || !after.ready() || *after.ReceiveOnlyTotalItems != total || after.Sequence != st.Sequence || !maps.Equal(after.RemoteSequence, st.RemoteSequence) {
		return nil, errRevertStale
	}
	encode.Encode(after)
	return map[string]any{"items": rows, "bytes": size, "revision": fmt.Sprintf("%x", digest.Sum(nil))}, nil
}

// Refuse all symlinks, including links that point back inside the space.
func revertDiskState(src *os.Root, name string, deleted bool) (os.FileInfo, error) {
	var component string
	var stat os.FileInfo
	for part := range strings.SplitSeq(name, "/") {
		component = filepath.Join(component, part)
		info, e := src.Lstat(component)
		if deleted && errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		if e != nil || isRevertLink(info) {
			return nil, errRevertScope
		}
		stat = info
	}
	if deleted || stat == nil {
		return nil, errRevertScope
	}
	return stat, nil
}

func verifyRevertDisk(ctx context.Context, src *os.Root, seen map[string]os.FileInfo) error {
	for name, old := range seen {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stat, err := revertDiskState(src, name, old == nil)
		if err != nil || old != nil && (!os.SameFile(old, stat) || old.Mode() != stat.Mode() || old.Size() != stat.Size() || !old.ModTime().Equal(stat.ModTime())) {
			return errRevertStale
		}
	}
	return nil
}

// The optional backup uses newly created files under a private, unique root.
func protectRevertItem(ctx context.Context, src, dst *os.Root, name string, item *revertFile, stat os.FileInfo, digest io.Writer) error {
	if item.Deleted {
		return nil
	}
	rel := filepath.FromSlash(name)
	if item.Type == "FILE_INFO_TYPE_DIRECTORY" {
		if !stat.IsDir() {
			return errRevertScope
		}
		if dst != nil && dst.MkdirAll(rel, 0700) != nil {
			return errRevertBackup
		}
		return nil
	}
	if !stat.Mode().IsRegular() || stat.Size() != item.Size || !stat.ModTime().Equal(item.Modified) {
		return errRevertScope
	}
	in, e := src.Open(rel)
	if e != nil {
		return errRevertScope
	}
	defer in.Close()
	current, e := in.Stat()
	if e != nil || !os.SameFile(stat, current) {
		return errRevertScope
	}
	var out *os.File
	if dst != nil {
		if dst.MkdirAll(filepath.Dir(rel), 0700) != nil {
			return errRevertBackup
		}
		out, e = dst.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return errRevertBackup
		}
		defer out.Close()
	}
	buf := make([]byte, min(max(item.Size, 1), 128*1024))
	hash := sha256.New()
	for {
		if ctx.Err() != nil {
			return errRevertScope
		}
		n, err := in.Read(buf)
		if n > 0 {
			hash.Write(buf[:n])
			if out != nil {
				if _, e = out.Write(buf[:n]); e != nil {
					return errRevertBackup
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return errRevertScope
		}
	}
	if out != nil && (out.Sync() != nil || out.Close() != nil) {
		return errRevertBackup
	}
	after, e := src.Lstat(rel)
	if e != nil || !os.SameFile(stat, after) || stat.Size() != after.Size() || !stat.ModTime().Equal(after.ModTime()) {
		return errRevertStale
	}
	digest.Write(hash.Sum(nil))
	return nil
}

func (m *Manager) revert(ctx context.Context, sp Space, req *RevertRequest) (result any, err error) {
	dispatched := false
	defer func() {
		if !dispatched && err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("撤销核对或备份超时（最长 12 秒），未提交撤销。请减少本地差异后重新预览。")
		}
	}()
	if sp.Mode != modeReceive || sp.Paused || sp.MarkerName == pendingMarker {
		return nil, errNative
	}
	dir, e := m.allowedDir(sp.Path)
	if e != nil || !containsDir(dir, sp.Path) || !containsDir(sp.Path, dir) {
		return nil, errRevertScope
	}
	src, e := os.OpenRoot(dir)
	if e != nil {
		return nil, errRevertScope
	}
	defer src.Close()
	if req == nil {
		return m.revertPlan(ctx, sp, src, nil)
	}
	if req.Confirm != sp.ID || req.SkipBackup != req.AcceptLoss || req.Revision == "" {
		return nil, errNative
	}
	var dst *os.Root
	backup := ""

	if !req.SkipBackup {
		state, e := os.OpenRoot(m.root)
		if e != nil {
			return nil, errRevertBackup
		}
		defer state.Close()
		const base = "revert-backups"
		if e = state.Mkdir(base, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, errRevertBackup
		}
		info, e := state.Lstat(base)
		if e != nil || !info.IsDir() || isRevertLink(info) {
			return nil, errRevertBackup
		}
		backup = base + "/" + time.Now().UTC().Format("20060102-150405") + "-" + rand.Text()
		if state.Mkdir(backup, 0700) != nil {
			return nil, errRevertBackup
		}
		// Remove this unique staging directory only before sending db/revert.
		defer func() {
			if !dispatched {
				_ = state.RemoveAll(backup)
			}
		}()
		dst, e = state.OpenRoot(backup)
		if e != nil {
			return nil, errRevertBackup
		}
		defer dst.Close()
		if dst.Mkdir("files", 0700) != nil {
			return nil, errRevertBackup
		}
		dst, e = dst.OpenRoot("files")
		if e != nil {
			return nil, errRevertBackup
		}
		defer dst.Close()
	}
	plan, e := m.revertPlan(ctx, sp, src, dst)
	if e != nil {
		return nil, e
	}
	if plan["revision"] != req.Revision || len(plan["items"].([]revertItem)) == 0 {
		return nil, errRevertStale
	}
	current, e := m.find(ctx, sp.ID)
	if e != nil || current.Path != sp.Path || current.Mode != modeReceive || current.Paused || current.MarkerName == pendingMarker || ctx.Err() != nil {
		return nil, errRevertStale
	}
	dispatched = true
	if e = m.rest(ctx, "POST", "db/revert?folder="+url.QueryEscape(sp.ID), nil, nil); e != nil {
		return nil, errors.New("无法确认撤销结果，请先刷新检查差异。")
	}
	status, e := m.revertStatus(ctx, sp.ID)
	return map[string]any{"backup": backup, "verified": e == nil && status.ready() && *status.ReceiveOnlyTotalItems == 0}, nil
}
