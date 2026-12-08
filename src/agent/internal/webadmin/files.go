package webadmin

import (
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
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"synccat/agent/internal/syncthing"
)

const maxUpload = 32 << 20
const maxText = 1 << 20

var errPath = errors.New("无法访问此空间内的路径。")
var errChanged = errors.New("文件已发生变化，请刷新后重新操作。")

type fileEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Directory  bool   `json:"directory"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modifiedAt"`
	Preview    string `json:"preview,omitempty"`
}

func relativePath(value string, allowRoot bool) (string, error) {
	if allowRoot && (value == "" || value == ".") {
		return ".", nil
	}
	if value == "." || len(value) > 4096 || !fs.ValidPath(value) || strings.ContainsAny(value, "\\:") || strings.ContainsFunc(value, unicode.IsControl) {
		return "", errPath
	}
	for _, part := range strings.Split(value, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 {
			return "", errPath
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
		mode, err := c.accessMode(ctx, space)
		if err != nil || (mode != "read" && mode != "write") {
			consoleError(w, http.StatusForbidden, errors.New("此空间未开放网页文件访问。"))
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

func listDirectory(root *os.Root, name, query string, offset int) (fileListing, error) {
	dir, err := openDirectory(root, name)
	if err != nil {
		return fileListing{}, errPath
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return fileListing{}, errPath
	}
	query = strings.ToLower(strings.TrimSpace(query))
	visible := entries[:0]
	for _, entry := range entries {
		if (entry.Type().IsRegular() || entry.IsDir()) && strings.Contains(strings.ToLower(entry.Name()), query) {
			if _, err := relativePath(entry.Name(), false); err == nil {
				visible = append(visible, entry)
			}
		}
	}
	sort.SliceStable(visible, func(i, j int) bool { return visible[i].IsDir() && !visible[j].IsDir() })
	start := min(max(0, offset), len(visible))
	end := min(start+200, len(visible))
	items := make([]fileEntry, 0, end-start)
	for _, entry := range visible[start:end] {
		info, err := entry.Info()
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			continue
		}
		kind := ""
		if info.Mode().IsRegular() {
			kind = previewKind(entry.Name())
		}
		items = append(items, fileEntry{entry.Name(), path.Join(name, entry.Name()), info.IsDir(), info.Size(), info.ModTime().UnixMilli(), kind})
	}
	return fileListing{Items: items, Next: nextOffset(end, len(visible))}, nil
}

func (c *Console) listFiles(w http.ResponseWriter, r *http.Request) {
	name, err := relativePath(r.URL.Query().Get("path"), true)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) {
		result, err := listDirectory(root, name, r.URL.Query().Get("q"), offset)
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
		fileEntry: fileEntry{path.Base(name), name, false, info.Size(), info.ModTime().UnixMilli(), previewKind(name)},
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
	if r.URL.Query().Get("view") == "preview" {
		switch previewKind(name) {
		case "image":
			w.Header().Set("Content-Type", mime.TypeByExtension(strings.ToLower(path.Ext(name))))
		case "text":
			if info.Size() > maxText {
				consoleError(w, http.StatusRequestEntityTooLarge, errors.New("文件超过文本预览上限。"))
				return
			}
			tag, err := fileTag(file)
			if err != nil {
				consoleError(w, http.StatusConflict, errChanged)
				return
			}
			w.Header().Set("ETag", tag)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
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

func fileTag(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, maxText+1)); err != nil {
		return "", err
	}
	_, err := file.Seek(0, io.SeekStart)
	return fmt.Sprintf("\"%x\"", hash.Sum(nil)), err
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
		if match != "" {
			if tag, err := fileTag(old); err != nil || tag != match || info.Size() > maxText {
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
	if create {
		if err := dir.Link(temp, base); err != nil {
			return errors.New("目标文件已存在或无法写入。")
		}
		return nil
	}
	if err := c.archive(ctx, space, name, reason, old, info); err != nil {
		return errors.New("无法归档现有版本。")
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
