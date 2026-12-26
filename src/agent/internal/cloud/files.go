package cloud

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	errReplaced = errors.New("本机文件或目录已被替换，请重新选择。")
	errPath     = errors.New("路径或文件名不安全，请重新选择。")
	errChanged  = errors.New("网盘项目已经变化或存在同名项，请刷新目录后重新核对。")
	errExists   = errors.New("目标已存在，已跳过。请改名或核对后选择覆盖单个文件。")
	errLocal    = errors.New("无法读写所选位置，请核对目录权限、可用空间和文件占用。")
)

func safeName(name string) bool {
	return name != "" && len(name) <= 1024 && strings.TrimSpace(name) == name && name != "." && name != ".." && !strings.HasSuffix(name, ".") &&
		strings.IndexFunc(name, unicode.IsControl) < 0 && !strings.ContainsAny(name, `*?"<>|`) && !strings.ContainsAny(name, "/\\:\x00\r\n") && utf8.ValidString(name) && filepath.IsLocal(name)
}
func safePath(p string, root bool) bool {
	if p == "" {
		return root
	}
	if len(p) > 4096 || !fs.ValidPath(p) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if !safeName(part) {
			return false
		}
	}
	return true
}
func parent(p string) string {
	dir := path.Dir(p)
	if dir == "." {
		return ""
	}
	return dir
}
func remote(p string) string { return "cloud:" + p }
func list(ctx context.Context, a Account, dir string) ([]Entry, error) {
	if !safePath(dir, true) {
		return nil, errPath
	}
	buf, err := run(ctx, a, []string{"lsjson", remote(dir)}, 5<<20, nil)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Name, ID, ModTime, MimeType string
		Size                        int64
		IsDir                       bool
	}
	if json.Unmarshal(buf, &raw) != nil {
		return nil, errors.New("网盘目录响应不完整。")
	}
	items := make([]Entry, 0, len(raw))
	seen := make(map[string]int)
	for _, v := range raw {
		e := Entry{Path: dirWithName(dir, v.Name), Name: v.Name, Folder: v.IsDir, Size: v.Size, Modified: v.ModTime, ObjectID: v.ID}
		if !safeName(v.Name) || !safePath(e.Path, false) {
			e.Unsupported = "该名称无法在本机安全操作。"
		}
		if !v.IsDir && (strings.HasPrefix(v.MimeType, "application/vnd.google-apps.") || v.Size < 0) {
			e.Unsupported = "请在网盘网页访问此项目。"
		}
		key := strings.ToLower(v.Name)
		if i, ok := seen[key]; ok {
			items[i].Duplicate = true
			e.Duplicate = true
		}
		seen[key] = len(items)
		items = append(items, e)
	}
	// Leave headroom for the sidecar's bounded 8 MiB line protocol.
	if data, err := json.Marshal(items); err != nil || len(data) > 6<<20 {
		return nil, errors.New("该目录条目过多，请先在网盘中拆分目录。")
	}
	return items, nil
}
func dirWithName(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}
func find(list []Entry, name string) (Entry, bool) {
	for _, e := range list {
		if strings.EqualFold(e.Name, name) {
			return e, true
		}
	}
	return Entry{}, false
}
func checkEntry(ctx context.Context, a Account, want Entry) ([]Entry, error) {
	if !safePath(want.Path, false) {
		return nil, errPath
	}
	entries, err := list(ctx, a, parent(want.Path))
	if err != nil {
		return nil, err
	}
	e, ok := find(entries, path.Base(want.Path))
	if !ok || e.Path != want.Path || e.Duplicate || e.Unsupported != "" || e.Folder != want.Folder || e.ObjectID != want.ObjectID || e.Modified != want.Modified || e.Size != want.Size {
		return nil, errChanged
	}
	return entries, nil
}
func operation(ctx context.Context, a Account, r Request) (any, error) {
	if !safePath(r.Path, r.Action == "list" || r.Action == "mkdir") {
		return nil, errPath
	}
	if r.Action == "list" {
		return list(ctx, a, r.Path)
	}
	if (r.Action == "rename" || r.Action == "mkdir") && !safeName(r.Name) {
		return nil, errPath
	}
	var args []string
	if r.Action == "mkdir" {
		entries, err := list(ctx, a, r.Path)
		if err != nil {
			return nil, err
		}
		if _, ok := find(entries, r.Name); ok {
			return nil, errExists
		}
		args = []string{"mkdir", remote(path.Join(r.Path, r.Name))}
	} else {
		entries, err := checkEntry(ctx, a, r.Entry)
		if err != nil {
			return nil, err
		}
		switch r.Action {
		case "preview":
			return preview(ctx, a, r.Entry)
		case "rename":
			if _, ok := find(entries, r.Name); ok {
				return nil, errExists
			}
			args = []string{"moveto", remote(r.Path), remote(path.Join(parent(r.Path), r.Name)), "--immutable"}
		case "delete":
			if r.Folder {
				args = []string{"purge", remote(r.Path)}
			} else {
				args = []string{"deletefile", remote(r.Path)}
			}
		default:
			return nil, errPath
		}
	}
	_, err := run(ctx, a, args, 128<<10, nil)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errCloudOffline
		}
		return nil, fmt.Errorf("%w 操作可能已部分完成，请刷新并核对原路径和目标后再试。", err)
	}
	return true, nil
}
func preview(ctx context.Context, a Account, e Entry) (any, error) {
	const limit = 1 << 20
	if e.Folder || e.Size < 0 || e.Size > limit {
		return nil, errors.New("仅支持预览不超过 1 MiB 的图片和纯文本。")
	}
	data, err := run(ctx, a, []string{"cat", remote(e.Path), "--count", "1048577"}, limit, nil)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != e.Size {
		return nil, errChanged
	}
	typ := http.DetectContentType(data)
	switch typ {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return map[string]string{"image": "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
	default:
		if utf8.Valid(data) && !strings.ContainsRune(string(data), 0) {
			return map[string]string{"text": string(data)}, nil
		}
		return nil, errors.New("此文件不支持预览，请下载后打开。")
	}
}
func (r Request) localInfo() (os.FileInfo, error) {
	file, err := os.Open(r.Local)
	if err != nil {
		return nil, errLocal
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() != (r.Action == "download" || r.Folder) || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errLocal
	}
	if r.selection != nil && !os.SameFile(r.selection, info) {
		return nil, errReplaced
	}
	return info, nil
}

func moveFiles(ctx context.Context, a Account, r Request, progress func(int64, int64)) error {
	if _, err := r.localInfo(); err != nil {
		return err
	}
	if r.Action == "upload" {
		return upload(ctx, a, r, progress)
	}
	if _, err := checkEntry(ctx, a, r.Entry); err != nil {
		return err
	}
	return download(ctx, a, r, progress)
}
func regularTree(ctx context.Context, root string, folder bool) error {
	info, err := os.Lstat(root)
	if err != nil || info.IsDir() != folder {
		return errLocal
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return errLocal
		}
		if !safeName(d.Name()) || d.Type()&os.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			return errPath
		}
		return nil
	})
}
func upload(ctx context.Context, a Account, r Request, progress func(int64, int64)) error {
	if err := regularTree(ctx, r.Local, r.Folder); err != nil {
		return err
	}
	name := filepath.Base(r.Local)
	entries, err := list(ctx, a, r.Path)
	if err != nil {
		return err
	}
	existing, found := find(entries, name)
	if found && (!r.Overwrite || r.Folder || existing.Folder || existing.Name != name || existing.Duplicate || existing.Unsupported != "") {
		return errExists
	}
	dst := remote(path.Join(r.Path, name))
	if found && (a.Kind == "drive" || a.Kind == "dropbox") {
		// rclone moveto deletes an existing destination before renaming.
		// Use the provider's file update API instead. Drive updates by ID
		// and Dropbox commits the replacement at the end of the upload.
		if _, err := checkEntry(ctx, a, existing); err != nil {
			return err
		}
		local, err := r.localInfo()
		if err != nil {
			return err
		}
		if r.selection != nil && (local.Size() != r.selection.Size() || !local.ModTime().Equal(r.selection.ModTime())) {
			return errChanged
		}
		_, err = run(ctx, a, []string{"copyto", r.Local, dst, "--ignore-times", "--inplace"}, 128<<10, progress)
		return err
	}
	// Upload under an unguessable sibling first. A failed PUT must not leave
	// a truncated final file or a partially populated destination directory.
	tempName := ".synccat-upload-" + rand.Text()
	tmp := remote(path.Join(r.Path, tempName))
	args := []string{"copyto", r.Local, tmp, "--immutable"}
	if r.Folder {
		args = []string{"copy", r.Local, tmp, "--create-empty-src-dirs", "--immutable"}
	}
	if _, err = run(ctx, a, args, 128<<10, progress); err != nil {
		return partialUpload(err, tempName)
	}
	if r.Folder {
		if err = compareTree(ctx, a, tmp, r.Local); err != nil {
			return partialUpload(err, tempName)
		}
	}
	fresh, err := list(ctx, a, r.Path)
	if err != nil {
		return partialUpload(err, tempName)
	}
	if got, ok := find(fresh, name); ok != found || got != existing {
		return partialUpload(errChanged, tempName)
	}
	staged, ok := find(fresh, tempName)
	if !ok || staged.Duplicate || staged.Folder != r.Folder {
		return partialUpload(errChanged, tempName)
	}
	if !r.Folder {
		local, err := r.localInfo()
		if err != nil || staged.Size != local.Size() || (r.selection != nil && !r.selection.ModTime().Equal(local.ModTime())) {
			return partialUpload(errChanged, tempName)
		}
	}
	args = []string{"moveto", tmp, dst}
	if found && a.Kind == "webdav" {
		// The caller authorized this specific replacement and we just
		// rechecked both objects. Let WebDAV do a single MOVE with
		// Overwrite: T. A separate DELETE would lose the original when
		// the server rejects MOVE or the connection drops between them.
		args = append(args, "--ignore-times", "--no-check-dest")
	} else {
		args = append(args, "--immutable")
	}
	if _, err = run(ctx, a, args, 128<<10, nil); err != nil {
		return partialUpload(err, tempName)
	}
	return nil
}

func partialUpload(err error, tempName string) error {
	return fmt.Errorf("%w 请检查云端是否保留了临时项 %s。", err, tempName)
}

// Compare the advertised regular-file tree to the staging area. Fail closed
// on duplicate or unmappable paths, including case collisions on Windows.
func compareTree(ctx context.Context, a Account, source, local string) error {
	buf, err := run(ctx, a, []string{"lsjson", source, "--recursive", "--no-mimetype"}, 16<<20, nil)
	if err != nil {
		return err
	}
	var rows []struct {
		Path  string
		IsDir bool
		Size  int64
	}
	if json.Unmarshal(buf, &rows) != nil {
		return errChanged
	}
	remoteTree := map[string]int64{}
	seen := map[string]bool{}
	for _, item := range rows {
		key := strings.ToLower(item.Path)
		if seen[key] || !safePath(item.Path, false) {
			return errChanged
		}
		seen[key] = true
		if item.IsDir {
			item.Size = -1
		}
		remoteTree[item.Path] = item.Size
	}
	localTree := map[string]int64{}
	err = filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errLocal
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == local {
			return nil
		}
		rel, err := filepath.Rel(local, p)
		if err != nil {
			return errPath
		}
		info, err := d.Info()
		if err != nil {
			return errLocal
		}
		n := info.Size()
		if d.IsDir() {
			n = -1
		}
		localTree[filepath.ToSlash(rel)] = n
		return nil
	})
	if err != nil {
		return err
	}
	if !maps.Equal(remoteTree, localTree) {
		return errChanged
	}
	return nil
}

func sameDownloadTarget(before, after os.FileInfo) bool {
	return after.Mode().IsRegular() && os.SameFile(before, after) &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func download(ctx context.Context, a Account, r Request, progress func(int64, int64)) error {
	dir, err := filepath.EvalSymlinks(r.Local)
	if err != nil || !filepath.IsAbs(dir) {
		return errLocal
	}
	dst := filepath.Join(dir, path.Base(r.Path))
	old, err := os.Lstat(dst)
	if err == nil && (!r.Overwrite || r.Folder || !old.Mode().IsRegular()) {
		return errExists
	}
	if err != nil && !os.IsNotExist(err) {
		return errLocal
	}
	if old != nil {
		// Windows Lstat may defer loading the file ID until SameFile is
		// called. Snapshot it from the open handle before the transfer,
		// then close the handle so other applications can replace the file.
		f, err := os.Open(dst)
		if err != nil {
			return errLocal
		}
		snapshot, err := f.Stat()
		f.Close()
		if err != nil || !sameDownloadTarget(old, snapshot) {
			return errChanged
		}
		old = snapshot
	}
	// Publish only after successful transfer. Never merge an existing directory.
	temp, err := os.MkdirTemp(dir, ".syncthing.synccat-cloud-*.tmp")
	if err != nil {
		return errLocal
	}
	defer os.RemoveAll(temp)
	partial := filepath.Join(temp, "content")
	args := []string{"copyto", remote(r.Path), partial}
	if r.Folder {
		if err = os.Mkdir(partial, 0700); err != nil {
			return errLocal
		}
		args = []string{"copy", remote(r.Path), partial, "--create-empty-src-dirs"}
	}
	if _, err = run(ctx, a, args, 128<<10, progress); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err = regularTree(ctx, partial, r.Folder); err != nil {
		return err
	}
	if r.Folder {
		if err = compareTree(ctx, a, remote(r.Path), partial); err != nil {
			return err
		}
	} else {
		info, err := os.Stat(partial)
		if err != nil || info.Size() != r.Size {
			return errChanged
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, err := r.localInfo(); err != nil {
		return err
	}
	now, err := os.Lstat(dst)
	if old == nil {
		if !os.IsNotExist(err) {
			return errExists
		}
		if publishNew(partial, dst, r.Folder) != nil {
			return errLocal
		}
		return nil
	} else if err != nil || !sameDownloadTarget(old, now) {
		return errChanged
	}
	if os.Rename(partial, dst) != nil {
		return errLocal
	}
	return nil
}
