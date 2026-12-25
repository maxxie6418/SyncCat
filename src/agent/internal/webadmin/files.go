package webadmin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"synccat/agent/internal/syncthing"
)

const maxUpload = 32 << 20
const maxText = 1 << 20

var errPath = errors.New("无法访问此空间内的路径。")
var errChanged = errors.New("文件已发生变化，请刷新后重新操作。")

type fileEntry struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Directory      bool   `json:"directory"`
	HasDirectories bool   `json:"hasDirectories,omitempty"`
	Size           int64  `json:"size"`
	ModifiedAt     int64  `json:"modifiedAt"`
	Preview        string `json:"preview,omitempty"`
}

func relativePath(value string, allowRoot bool) (string, error) {
	if allowRoot && (value == "" || value == ".") {
		return ".", nil
	}
	return validatePath(value, false)
}

// Desktop activity may name dot directories. This never grants file access.
func validatePath(value string, localActivity bool) (string, error) {
	if value == "." || len(value) > 4096 || !fs.ValidPath(value) || strings.ContainsAny(value, "\\:") || strings.ContainsFunc(value, unicode.IsControl) {
		return "", errPath
	}
	for part := range strings.SplitSeq(value, "/") {
		if len(part) > 255 {
			return "", errPath
		}
		if strings.HasPrefix(part, ".") {
			if !localActivity {
				return "", errPath
			}
			switch strings.ToLower(part) {
			case ".stfolder", ".stignore", ".stversions", ".synccat", ".synccat.pending":
				return "", errPath
			}
			if strings.HasPrefix(strings.ToLower(part), ".syncthing.") {
				return "", errPath
			}
		}
	}
	return value, nil
}

func openDirectory(root *os.Root, name string) (*os.Root, error) {
	current, err := root.OpenRoot(".")
	if err != nil {
		return nil, errPath
	}
	if name == "." {
		return current, nil
	}
	for _, part := range strings.Split(name, "/") {
		info, err := current.Lstat(part)
		if err != nil || !info.IsDir() {
			current.Close()
			return nil, errPath
		}
		next, err := current.OpenRoot(part)
		current.Close()
		if err != nil {
			return nil, errPath
		}
		current = next
		opened, err := current.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			current.Close()
			return nil, errPath
		}
	}
	return current, nil
}

func openRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errPath
	}
	file, err := openFileForRead(root, name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return nil, nil, errPath
	}
	return file, opened, nil
}

func (c *Console) spaceRoot(ctx context.Context, id string) (*os.Root, error) {
	result, err := c.Manager.Action(ctx, syncthing.Request{Action: "space_path", ID: id})
	if err != nil {
		return nil, errPath
	}
	spacePath, ok := result.(string)
	if !ok {
		return nil, errPath
	}
	storageRoot := c.Manager.ServiceStorageRoot(spacePath)
	if storageRoot == "" {
		return nil, errPath
	}
	rel, err := filepath.Rel(storageRoot, spacePath)
	if err != nil || rel == "." {
		return nil, errPath
	}
	name, err := relativePath(filepath.ToSlash(rel), false)
	if err != nil {
		return nil, errPath
	}
	volume, err := os.OpenRoot(storageRoot)
	if err != nil {
		return nil, errPath
	}
	defer volume.Close()
	return openDirectory(volume, name)
}

func (c *Console) withSpace(w http.ResponseWriter, r *http.Request, fn func(context.Context, string, *os.Root)) {
	space := r.URL.Query().Get("space")
	c.withManager(w, r, func(ctx context.Context) {
		if !c.requireFileAccess(ctx, w, space, false) {
			return
		}
		root, err := c.spaceRoot(ctx, space)
		if err != nil {
			consoleError(w, http.StatusNotFound, err)
			return
		}
		defer root.Close()
		fn(ctx, space, root)
	})
}

func previewKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md", ".csv", ".json", ".log", ".xml", ".yml", ".yaml":
		return "text"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "image"
	}
	return ""
}

type fileListing struct {
	Items []fileEntry `json:"items"`
	Next  int         `json:"next,omitempty"`
}

// Cache names only, never handles or permissions. Every page opens the
// authorized directory again and checks the actual files it returns.
type directoryCache struct {
	last atomic.Pointer[directorySnapshot]
}

type directorySnapshot struct {
	info  os.FileInfo
	query string
	names []string
	until time.Time
}

func (cache *directoryCache) list(root *os.Root, name, query string, offset int) (fileListing, error) {
	dir, err := openDirectory(root, name)
	if err != nil {
		return fileListing{}, errPath
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return fileListing{}, errPath
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fileListing{}, errPath
	}
	query = strings.ToLower(strings.TrimSpace(query))
	start := max(0, offset)
	if hit := cache.last.Load(); start > 0 && hit != nil && hit.query == query && time.Now().Before(hit.until) && info.ModTime().Equal(hit.info.ModTime()) && os.SameFile(info, hit.info) {
		start = min(start, len(hit.names))
		end := min(start+200, len(hit.names))
		items := make([]fileEntry, 0, end-start)
		for _, child := range hit.names[start:end] {
			meta, e := dir.Lstat(child)
			if e == nil && (meta.IsDir() || meta.Mode().IsRegular()) {
				items = append(items, listedFile(dir, name, child, meta, query == ""))
			}
		}
		return fileListing{Items: items, Next: nextOffset(end, len(hit.names))}, nil
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return fileListing{}, errPath
	}
	visible := entries[:0]
	size := 0
	for _, entry := range entries {
		child := entry.Name()
		if (!entry.Type().IsRegular() && !entry.IsDir()) || (query != "" && !strings.Contains(strings.ToLower(child), query)) {
			continue
		}
		if _, err := relativePath(child, false); err == nil {
			visible = append(visible, entry)
			size += len(child)
		}
	}
	slices.SortFunc(visible, func(a, b fs.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name(), b.Name())
	})
	// Windows ReadDir already returns metadata. On small directories
	// re-enumerating costs less than issuing 200 separate Lstat calls.
	threshold := 200
	if runtime.GOOS == "windows" {
		threshold = 5000
	}
	if len(entries) >= threshold && len(visible) > 200 && len(visible) <= 50000 && size+len(query) <= 2<<20 {
		names := make([]string, len(visible))
		for i, e := range visible {
			names[i] = e.Name()
		}
		cache.last.Store(&directorySnapshot{info, query, names, time.Now().Add(10 * time.Second)})
	} else {
		cache.last.Store(nil)
	}
	start = min(start, len(visible))
	end := min(start+200, len(visible))
	items := make([]fileEntry, 0, end-start)
	for _, entry := range visible[start:end] {
		meta, e := entry.Info()
		if e == nil && (meta.IsDir() || meta.Mode().IsRegular()) {
			items = append(items, listedFile(dir, name, entry.Name(), meta, query == ""))
		}
	}
	return fileListing{Items: items, Next: nextOffset(end, len(visible))}, nil
}

// Probe only the first batch of immediate children. A positive hint lets
// the tree expand before navigation. Opening a folder always reads its real listing.
func hasChildDirectory(dir *os.Root, child string, info os.FileInfo) bool {
	f, err := dir.Open(child)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return false
	}
	entries, _ := f.ReadDir(32)
	for _, entry := range entries {
		if entry.IsDir() {
			if _, err := relativePath(entry.Name(), false); err == nil {
				return true
			}
		}
	}
	return false
}

func listedFile(dir *os.Root, parent, child string, info os.FileInfo, probe bool) fileEntry {
	kind := ""
	if info.Mode().IsRegular() {
		kind = previewKind(child)
	}
	return fileEntry{Name: child, Path: path.Join(parent, child), Directory: info.IsDir(),
		HasDirectories: probe && info.IsDir() && hasChildDirectory(dir, child, info),
		Size:           info.Size(), ModifiedAt: info.ModTime().UnixMilli(), Preview: kind}
}

func (c *Console) listFiles(w http.ResponseWriter, r *http.Request) {
	name, err := relativePath(r.URL.Query().Get("path"), true)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) {
		result, err := c.directories.list(root, name, r.URL.Query().Get("q"), offset)
		if err != nil {
			consoleError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func nextOffset(end, length int) int {
	if end < length {
		return end
	}
	return 0
}

func (c *Console) getFile(w http.ResponseWriter, r *http.Request) {
	name, err := relativePath(r.URL.Query().Get("path"), false)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	var file *os.File
	var info fs.FileInfo
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) {
		dir, err := openDirectory(root, path.Dir(name))
		if err == nil {
			defer dir.Close()
			file, info, err = openRegular(dir, path.Base(name))
		}
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
		}
	})
	if file != nil {
		defer file.Close()
		if r.URL.Query().Get("view") == "info" {
			writeJSON(w, http.StatusOK, c.describeFile(r.Context(), r.URL.Query().Get("space"), name, file, info))
			return
		}
		serveFile(w, r, file, path.Base(name), info)
	}
}

type fileDetails struct {
	fileEntry
	CreatedAt     int64 `json:"createdAt,omitempty"`
	LastAppliedAt int64 `json:"lastAppliedAt,omitempty"`
}

// Called only after the selected file has been opened within its authorized space.
// A local apply event is historical evidence for this path, not a peer receipt.
func (c *Console) describeFile(ctx context.Context, space, name string, file *os.File, info fs.FileInfo) fileDetails {
	details := fileDetails{
		fileEntry: fileEntry{Name: path.Base(name), Path: name, Size: info.Size(), ModifiedAt: info.ModTime().UnixMilli(), Preview: previewKind(name)},
		CreatedAt: creationTime(file, info),
	}
	if c.Activity != nil {
		bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		var at int64
		var action string
		err := c.Activity.db.QueryRowContext(bounded, `SELECT at, action FROM activity
 WHERE space = ? AND path = ? AND action IN ('applied', 'deleted') AND at <= ?
 ORDER BY at DESC, id DESC LIMIT 1`, space, name, time.Now().UnixMilli()).Scan(&at, &action)
		if err == nil && action == "applied" {
			details.LastAppliedAt = at
		}
	}
	return details
}

func serveFile(w http.ResponseWriter, r *http.Request, file *os.File, name string, info fs.FileInfo) {
	if revision := r.URL.Query().Get("revision"); revision != "" {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
		if tag, err := recoveryTag(file); err != nil || tag != revision {
			consoleError(w, http.StatusConflict, errChanged)
			return
		}
	}
	if r.URL.Query().Get("view") == "preview" {
		switch previewKind(name) {
		case "image":
			w.Header().Set("Content-Type", mime.TypeByExtension(strings.ToLower(path.Ext(name))))
		case "text":
			if info.Size() > maxText {
				consoleError(w, http.StatusRequestEntityTooLarge, errors.New("文件超过文本预览上限。"))
				return
			}
			text, err := readEditableText(file)
			if err != nil {
				consoleError(w, http.StatusUnsupportedMediaType, err)
				return
			}
			w.Header().Set("ETag", text.tag)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(text.body))
			return
		default:
			consoleError(w, http.StatusUnsupportedMediaType, errors.New("此格式支持下载。"))
			return
		}
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
	http.ServeContent(w, r, name, info.ModTime(), file)
}

// Both editors work on the same LF text. The ETag covers the original bytes,
// including formatting the browser cannot preserve in a textarea.
type editableText struct {
	body      []byte
	tag       string
	bom, crlf bool
}

var utf8BOM = []byte{0xef, 0xbb, 0xbf}
var errTextFormat = errors.New("文本编码或换行格式无法无损编辑，请下载原件或用本机应用打开。")

func parseEditableText(raw []byte) (editableText, error) {
	if len(raw) > maxText || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return editableText{}, errTextFormat
	}
	t := editableText{tag: fmt.Sprintf("\"%x\"", sha256.Sum256(raw))}
	t.body, t.bom = bytes.CutPrefix(raw, utf8BOM)
	if bytes.HasPrefix(t.body, utf8BOM) {
		return editableText{}, errTextFormat
	}
	if bytes.IndexByte(t.body, '\r') >= 0 {
		pairs := bytes.Count(t.body, []byte("\r\n"))
		if pairs != bytes.Count(t.body, []byte("\r")) || pairs != bytes.Count(t.body, []byte("\n")) {
			return editableText{}, errTextFormat
		}
		t.crlf = true
		t.body = bytes.ReplaceAll(t.body, []byte("\r\n"), []byte("\n"))
	}
	return t, nil
}

func readEditableText(file *os.File) (editableText, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return editableText{}, errChanged
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxText+1))
	if _, seekErr := file.Seek(0, io.SeekStart); err != nil || seekErr != nil {
		return editableText{}, errChanged
	}
	return parseEditableText(raw)
}

func (t editableText) encode(source io.Reader) (io.Reader, error) {
	raw, err := io.ReadAll(io.LimitReader(source, maxText+1))
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, utf8BOM) {
		return nil, errors.New("正文开头含有额外的 BOM 字符，请移除后再保存。")
	}
	next, err := parseEditableText(raw)
	if err != nil {
		return nil, err
	}
	body := next.body
	if t.crlf {
		body = bytes.ReplaceAll(body, []byte("\n"), []byte("\r\n"))
	}
	if t.bom {
		body = append(bytes.Clone(utf8BOM), body...)
	}
	if len(body) > maxText {
		return nil, errors.New("保留原编码和换行后文本超过 1 MiB，未保存。")
	}
	return bytes.NewReader(body), nil
}

func randomName() string {
	return hex.EncodeToString(randBytes())
}

func randBytes() []byte {
	var value [16]byte
	rand.Read(value[:])
	return value[:]
}

func (c *Console) putFile(w http.ResponseWriter, r *http.Request) {
	if !c.mayWrite(r.Context(), w, r.URL.Query().Get("space")) {
		return
	}
	name, err := relativePath(r.URL.Query().Get("path"), false)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	match := r.Header.Get("If-Match")
	create := match == "" && r.Header.Get("If-None-Match") == "*"
	if !create && (match == "" || previewKind(name) != "text") {
		consoleError(w, http.StatusPreconditionRequired, errors.New("编辑文本前请先读取文件版本。"))
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	staged, err := os.CreateTemp(c.State, ".web-upload-")
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法暂存上传。"))
		return
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	limit := int64(maxText)
	if create {
		limit = maxUpload
	}
	if n, err := io.Copy(staged, io.LimitReader(r.Body, limit+1)); err != nil || n > limit {
		consoleError(w, http.StatusRequestEntityTooLarge, errors.New("文件超过此操作的大小上限。"))
		return
	}
	if _, err := staged.Seek(0, io.SeekStart); err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取暂存文件。"))
		return
	}
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		if !c.mayWrite(ctx, w, space) {
			return
		}
		err := c.replaceFile(ctx, root, space, name, staged, match, create, "edit")
		if err != nil {
			consoleError(w, http.StatusConflict, err)
			return
		}
		action := "edit"
		if create {
			action = "upload"
		}
		c.logFileAction(ctx, space, name, action)
		writeJSON(w, http.StatusOK, map[string]string{"path": name})
	})
}

func (c *Console) replaceFile(ctx context.Context, root *os.Root, space, name string, source io.Reader, match string, create bool, reason string) error {
	return c.replaceFileChecked(ctx, root, space, name, source, match, create, reason, nil)
}

func (c *Console) replaceFileChecked(ctx context.Context, root *os.Root, space, name string, source io.Reader, match string, create bool, reason string, beforeCommit func() error) error {
	if (!create && match == "") || (create && match != "" && match != missingTarget) {
		return errChanged
	}
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return errPath
	}
	defer dir.Close()
	base := path.Base(name)
	mode := fs.FileMode(0600)
	var old *os.File
	var info fs.FileInfo
	if !create {
		old, info, err = openRegular(dir, base)
		if err != nil {
			return errChanged
		}
		defer old.Close()
		if reason == "edit" {
			text, err := readEditableText(old)
			if err != nil {
				return err
			}
			if text.tag != match || info.Size() > maxText {
				return errChanged
			}
			source, err = text.encode(source)
			if err != nil {
				return err
			}
		} else {
			if tag, err := recoveryTag(old); err != nil || tag != match {
				return errChanged
			}
		}
		mode = info.Mode().Perm()
	}
	temp := ".syncthing.synccat-" + randomName() + ".tmp"
	output, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errors.New("无法创建文件。")
	}
	defer dir.Remove(temp)
	_, copyErr := io.Copy(output, source)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("保存文件失败。")
	}
	if !create {
		if err := c.archive(ctx, space, name, reason, old, info); err != nil {
			return errors.New("无法归档现有版本。")
		}
	}
	if beforeCommit != nil {
		if err := beforeCommit(); err != nil {
			return err
		}
	}
	if create {
		if err := dir.Link(temp, base); err != nil {
			if errors.Is(err, fs.ErrExist) && match == missingTarget {
				return errChanged
			}
			return errors.New("目标文件已存在或无法写入。")
		}
		return nil
	}
	// An external writer can preserve size and timestamp. Match the bytes
	// again after staging and archiving for edits as well as restores.
	tag, err := recoveryTag(old)
	if err != nil || (reason == "edit" && `"`+tag+`"` != match) || (reason != "edit" && tag != match) {
		return errChanged
	}
	current, err := dir.Lstat(base)
	if err != nil || !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return errChanged
	}
	if err := old.Close(); err != nil {
		return errChanged
	}
	if err := dir.Rename(temp, base); err != nil {
		return errors.New("替换文件失败。")
	}
	return nil
}
