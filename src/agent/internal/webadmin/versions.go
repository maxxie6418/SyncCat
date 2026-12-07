package webadmin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"synccat/agent/internal/syncthing"
)

type versionEntry struct {
	ID         string `json:"id"`
	Space      string `json:"space"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modifiedAt"`
	ArchivedAt int64  `json:"archivedAt"`
}

var conflictPattern = regexp.MustCompile(`^(.+)\.sync-conflict-[0-9]{8}-[0-9]{6}-[A-Z0-9]+(\.[^/]*)?$`)

type conflictEntry struct {
	Path       string `json:"path"`
	Original   string `json:"original"`
	ModifiedAt int64  `json:"modifiedAt"`
}

func (c *Console) archiveRoot() (*os.Root, error) {
	dir := filepath.Join(c.State, "web-file-versions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func (c *Console) archive(ctx context.Context, space, name, reason string, file *os.File, info fs.FileInfo) error {
	root, err := c.archiveRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	id := randomName()
	version := versionEntry{id, space, name, reason, info.Size(), info.ModTime().UnixMilli(), time.Now().UnixMilli()}
	data, err := json.Marshal(version)
	if err != nil {
		return err
	}
	copyFile, err := root.OpenFile(id+".data", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(copyFile, file)
	syncErr := copyFile.Sync()
	closeErr := copyFile.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = root.Remove(id + ".data")
		return err
	}
	if err := root.WriteFile(id+".json", data, 0600); err != nil {
		_ = root.Remove(id + ".data")
		_ = root.Remove(id + ".json")
		return err
	}
	c.logFileAction(ctx, space, name, "archived")
	return nil
}

func readVersion(root *os.Root, id, space string) (versionEntry, error) {
	var version versionEntry
	if bytes, err := hex.DecodeString(id); err != nil || len(bytes) != 16 {
		return version, errPath
	}
	data, err := root.ReadFile(id + ".json")
	if err != nil || json.Unmarshal(data, &version) != nil || version.ID != id || version.Space != space {
		return version, errPath
	}
	if _, err := relativePath(version.Path, false); err != nil {
		return version, errPath
	}
	return version, nil
}

func conflicts(root *os.Root) []conflictEntry {
	items := []conflictEntry{}
	_ = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if name == "." {
			return nil
		}
		if _, err := relativePath(name, false); err != nil {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if len(items) >= 200 {
			return fs.SkipAll
		}
		matches := conflictPattern.FindStringSubmatch(path.Base(name))
		if len(matches) != 3 || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			items = append(items, conflictEntry{name, path.Join(path.Dir(name), matches[1]+matches[2]), info.ModTime().UnixMilli()})
		}
		return nil
	})
	return items
}

func (c *Console) listVersions(w http.ResponseWriter, r *http.Request) {
	var authorized *os.Root
	var engine []versionEntry
	var policy syncthing.Versioning
	var engineError bool
	space := r.URL.Query().Get("space")
	c.withSpace(w, r, func(ctx context.Context, _ string, root *os.Root) {
		var err error
		if authorized, err = root.OpenRoot("."); err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		engine, policy, err = c.engineVersions(ctx, space)
		engineError = err != nil
	})
	if authorized == nil {
		return
	}
	defer authorized.Close()
	root, err := c.archiveRoot()
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("版本存储不可用。"))
		return
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取版本清单。"))
		return
	}
	items := make([]versionEntry, 0, len(entries)/2)
	items = append(items, engine...)
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), ".json"); ok && entry.Type().IsRegular() {
			if version, err := readVersion(root, id, space); err == nil {
				items = append(items, version)
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ArchivedAt > items[j].ArchivedAt })
	kind, count, editable := policyInfo(policy)
	writeJSON(w, http.StatusOK, map[string]any{"versions": items, "conflicts": conflicts(authorized), "policy": kind,
		"keep": count, "policyEditable": editable && !engineError, "engineError": engineError})
}

func (c *Console) getVersion(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if strings.HasPrefix(id, "engine-") {
		var file *os.File
		var info fs.FileInfo
		var version versionEntry
		c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
			var err error
			file, info, version, err = c.openEngineVersion(ctx, root, space, id)
			if err != nil {
				consoleError(w, http.StatusNotFound, errPath)
			}
		})
		if file != nil {
			defer file.Close()
			serveFile(w, r, file, path.Base(version.Path), info)
		}
		return
	}
	var allowed bool
	c.withSpace(w, r, func(context.Context, string, *os.Root) { allowed = true })
	if !allowed {
		return
	}
	root, err := c.archiveRoot()
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("版本存储不可用。"))
		return
	}
	defer root.Close()
	version, err := readVersion(root, r.URL.Query().Get("id"), r.URL.Query().Get("space"))
	if err != nil {
		consoleError(w, http.StatusNotFound, errPath)
		return
	}
	file, info, err := openRegular(root, version.ID+".data")
	if err != nil {
		consoleError(w, http.StatusNotFound, errPath)
		return
	}
	defer file.Close()
	serveFile(w, r, file, path.Base(version.Path), info)
}

func (c *Console) restoreVersion(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	c.withSpace(w, r, func(ctx context.Context, space string, dest *os.Root) {
		if !c.mayWrite(ctx, w, space) {
			return
		}
		if strings.HasPrefix(input.ID, "engine-") {
			file, _, version, err := c.openEngineVersion(ctx, dest, space, input.ID)
			if err != nil {
				consoleError(w, http.StatusNotFound, errPath)
				return
			}
			defer file.Close()
			c.restoreFile(ctx, w, dest, space, version.Path, file)
			return
		}
		root, err := c.archiveRoot()
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("版本存储不可用。"))
			return
		}
		defer root.Close()
		version, err := readVersion(root, input.ID, space)
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		file, _, err := openRegular(root, version.ID+".data")
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		defer file.Close()
		c.restoreFile(ctx, w, dest, space, version.Path, file)
	})
}

func (c *Console) restoreFile(ctx context.Context, w http.ResponseWriter, dest *os.Root, space, name string, file io.Reader) {
	parent := path.Dir(name)
	if parent != "." {
		if err := dest.MkdirAll(parent, 0700); err != nil {
			consoleError(w, http.StatusConflict, errPath)
			return
		}
	}
	_, err := dest.Lstat(name)
	if err := c.replaceFile(ctx, dest, space, name, file, "", errors.Is(err, fs.ErrNotExist), "restore"); err != nil {
		consoleError(w, http.StatusConflict, err)
		return
	}
	c.logFileAction(ctx, space, name, "restore")
	writeJSON(w, http.StatusOK, map[string]string{"path": name})
}

func (c *Console) resolveConflict(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Path string `json:"path"`
		Keep string `json:"keep"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	name, err := relativePath(input.Path, false)
	match := conflictPattern.FindStringSubmatch(path.Base(name))
	if err != nil || len(match) != 3 || (input.Keep != "original" && input.Keep != "conflict") {
		consoleError(w, http.StatusBadRequest, errPath)
		return
	}
	original := path.Join(path.Dir(name), match[1]+match[2])
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		if !c.mayWrite(ctx, w, space) {
			return
		}
		dir, err := openDirectory(root, path.Dir(name))
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		defer dir.Close()
		file, info, err := openRegular(dir, path.Base(name))
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		defer file.Close()
		if err := c.archive(ctx, space, original, "conflict", file, info); err != nil {
			consoleError(w, http.StatusConflict, errors.New("无法归档冲突版本。"))
			return
		}
		if input.Keep == "conflict" {
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				consoleError(w, http.StatusConflict, errChanged)
				return
			}
			_, err := dir.Lstat(path.Base(original))
			if err := c.replaceFile(ctx, root, space, original, file, "", errors.Is(err, fs.ErrNotExist), "conflict"); err != nil {
				consoleError(w, http.StatusConflict, err)
				return
			}
		} else if current, err := dir.Lstat(path.Base(original)); err != nil || !current.Mode().IsRegular() {
			consoleError(w, http.StatusConflict, errors.New("原文件已不存在，请选择保留冲突版本。"))
			return
		}
		current, err := dir.Lstat(path.Base(name))
		if err != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
			consoleError(w, http.StatusConflict, errChanged)
			return
		}
		if err := dir.Remove(path.Base(name)); err != nil {
			consoleError(w, http.StatusConflict, errors.New("版本已归档，无法移除冲突副本。"))
			return
		}
		c.logFileAction(ctx, space, original, "conflict")
		writeJSON(w, http.StatusOK, map[string]string{"path": original})
	})
}
