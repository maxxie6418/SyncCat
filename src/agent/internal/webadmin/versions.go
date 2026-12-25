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

func (c *Console) operationRoot(ctx context.Context, space string) (*os.Root, error) {
	if c.Manager != nil {
		v, err := c.Manager.Versioning(ctx, space)
		if err != nil {
			return nil, err
		}
		if c.Manager.UsesManagedArchive(space, v) {
			return c.Manager.OpenArchiveDirectory(ctx, space, v, true)
		}
	}
	return c.archiveRoot()
}

// Only collect entries committed by this synchronous recovery request.
type createdArchivesKey struct{}

func (c *Console) archive(ctx context.Context, space, name, reason string, file *os.File, info fs.FileInfo) error {
	root, err := c.operationRoot(ctx, space)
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
	written, copyErr := io.Copy(copyFile, file)
	if written != info.Size() && copyErr == nil {
		copyErr = io.ErrUnexpectedEOF
	}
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
	if created, ok := ctx.Value(createdArchivesKey{}).(*[]versionEntry); ok {
		*created = append(*created, version)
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

func conflicts(ctx context.Context, root *os.Root) []conflictEntry {
	items := []conflictEntry{}
	_ = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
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
	if r.URL.Query().Has("review") {
		c.reviewRecovery(w, r)
		return
	}
	view := r.URL.Query().Get("view")
	var authorized *os.Root
	var engine []versionEntry
	var policy syncthing.Versioning
	var engineError, writable bool
	space := r.URL.Query().Get("space")
	c.withSpace(w, r, func(ctx context.Context, _ string, root *os.Root) {
		var err error
		if authorized, err = root.OpenRoot("."); err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		if view == "conflicts" {
			return
		}
		mode, err := c.accessMode(ctx, space)
		writable = err == nil && mode == "write"
		engine, policy, err = c.engineVersions(ctx, space)
		engineError = err != nil
	})
	if authorized == nil {
		return
	}
	defer authorized.Close()
	if view == "conflicts" {
		items := conflicts(r.Context(), authorized)
		if r.Context().Err() == nil {
			writeJSON(w, http.StatusOK, map[string]any{"conflicts": items})
		}
		return
	}
	root, err := c.archiveRoot()
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("版本存储不可用。"))
		return
	}
	defer root.Close()
	roots := []*os.Root{root}
	if c.Manager.UsesManagedArchive(space, policy) {
		if active, e := c.Manager.OpenArchiveDirectory(r.Context(), space, policy, true); e == nil {
			defer active.Close()
			roots = append(roots, active)
		} else {
			engineError = true
		}
	}
	items := append([]versionEntry{}, engine...)
	for _, root := range roots {
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取版本清单。"))
			return
		}

		for _, entry := range entries {
			if id, ok := strings.CutSuffix(entry.Name(), ".json"); ok && entry.Type().IsRegular() {
				if version, err := readVersion(root, id, space); err == nil {
					items = append(items, version)
				}
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ArchivedAt > items[j].ArchivedAt })
	// Older clients expect both lists in a single response.
	var found []conflictEntry
	if view != "versions" {
		found = conflicts(r.Context(), authorized)
	}
	kind, count, editable := policyInfo(policy)
	writeJSON(w, http.StatusOK, map[string]any{"versions": items, "conflicts": found, "policy": kind,
		"keep": count, "writable": writable, "policyEditable": writable && editable && !engineError, "engineError": engineError})
}

func (c *Console) openVersion(ctx context.Context, root *os.Root, space, id string) (*os.File, fs.FileInfo, versionEntry, error) {
	if strings.HasPrefix(id, "engine-") {
		return c.openEngineVersion(ctx, root, space, id)
	}
	archive, err := c.archiveRoot()
	if err != nil {
		return nil, nil, versionEntry{}, err
	}
	defer archive.Close()
	version, err := readVersion(archive, id, space)
	if err != nil && c.Manager != nil {
		v, e := c.Manager.Versioning(ctx, space)
		if e == nil && c.Manager.UsesManagedArchive(space, v) {
			archive, err = c.Manager.OpenArchiveDirectory(ctx, space, v, true)
			if err != nil {
				return nil, nil, versionEntry{}, err
			}
			defer archive.Close()
			version, err = readVersion(archive, id, space)
		}
	}
	if err != nil {
		return nil, nil, versionEntry{}, err
	}
	file, info, err := openRegular(archive, version.ID+".data")
	return file, info, version, err
}

func (c *Console) getVersion(w http.ResponseWriter, r *http.Request) {
	var file *os.File
	var info fs.FileInfo
	var version versionEntry
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		var err error
		file, info, version, err = c.openVersion(ctx, root, space, r.URL.Query().Get("id"))
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
		}
	})
	if file != nil {
		defer file.Close()
		serveFile(w, r, file, path.Base(version.Path), info)
	}
}

func (c *Console) restoreVersion(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID     string         `json:"id"`
		Target string         `json:"target"`
		Review recoveryReview `json:"review"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	c.withSpace(w, r, func(ctx context.Context, space string, dest *os.Root) {
		if !c.mayWrite(ctx, w, space) || !input.Review.required(w) {
			return
		}
		file, _, version, err := c.openVersion(ctx, dest, space, input.ID)
		if err != nil {
			consoleError(w, http.StatusConflict, errChanged)
			return
		}
		defer file.Close()
		var created []versionEntry
		ctx = context.WithValue(ctx, createdArchivesKey{}, &created)
		if input.Target != "" {
			version.Path, err = relativePath(input.Target, false)
			if err != nil {
				consoleError(w, http.StatusBadRequest, errPath)
				return
			}
			input.Review.Target = missingTarget
			err = c.replaceReviewed(ctx, dest, space, version.Path, file, input.Review, "restore", nil)
		} else {
			err = c.restoreFile(ctx, dest, space, version.Path, file, input.Review)
		}
		if err != nil {
			consoleError(w, http.StatusConflict, err)
			return
		}
		c.logFileAction(ctx, space, version.Path, "restore")
		writeJSON(w, http.StatusOK, map[string]any{"path": version.Path, "archives": created})
	})
}

func (c *Console) restoreFile(ctx context.Context, dest *os.Root, space, name string, file *os.File, review recoveryReview) error {
	if tag, err := recoveryTag(file); err != nil || tag != review.Source {
		return errChanged
	}
	if review.Target == missingTarget && path.Dir(name) != "." {
		if err := dest.MkdirAll(path.Dir(name), 0700); err != nil {
			return errPath
		}
	}
	return c.replaceReviewed(ctx, dest, space, name, file, review, "restore", nil)
}

func conflictPaths(value string) (string, string, error) {
	name, err := relativePath(value, false)
	match := conflictPattern.FindStringSubmatch(path.Base(name))
	if err != nil || len(match) != 3 {
		return "", "", errPath
	}
	original, err := relativePath(path.Join(path.Dir(name), match[1]+match[2]), false)
	return name, original, err
}

func (c *Console) resolveConflict(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Path   string         `json:"path"`
		Keep   string         `json:"keep"`
		Review recoveryReview `json:"review"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	name, original, err := conflictPaths(input.Path)
	if err != nil || (input.Keep != "original" && input.Keep != "conflict") {
		consoleError(w, http.StatusBadRequest, errPath)
		return
	}
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		if !c.mayWrite(ctx, w, space) || !input.Review.required(w) {
			return
		}
		var created []versionEntry
		ctx = context.WithValue(ctx, createdArchivesKey{}, &created)
		if err := c.resolveReviewedConflict(ctx, root, space, name, original, input.Keep, input.Review); err != nil {
			consoleError(w, http.StatusConflict, err)
			return
		}
		c.logFileAction(ctx, space, original, "conflict")
		writeJSON(w, http.StatusOK, map[string]any{"path": original, "archives": created})
	})
}

func (c *Console) resolveReviewedConflict(ctx context.Context, root *os.Root, space, name, original, keep string, review recoveryReview) error {
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return errChanged
	}
	defer dir.Close()
	file, info, err := openRegular(dir, path.Base(name))
	if err != nil {
		return errChanged
	}
	defer file.Close()
	if current, err := reviewFiles(root, original, file); err != nil || current != review {
		return errChanged
	}
	if keep == "original" && review.Target == missingTarget {
		return errors.New("原文件已不存在，请选择保留冲突版本。")
	}
	if err := c.archive(ctx, space, original, "conflict", file, info); err != nil {
		return errors.New("无法归档冲突版本。")
	}
	checkCopy := func() error {
		tag, err := recoveryTag(file)
		current, statErr := dir.Lstat(path.Base(name))
		if err != nil || tag != review.Source || statErr != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
			return errChanged
		}
		return nil
	}
	if keep == "conflict" {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return errChanged
		}
		if err := c.replaceReviewed(ctx, root, space, original, file, review, "conflict", checkCopy); err != nil {
			return err
		}
	} else if tag, err := recoveryTarget(root, original); err != nil || tag != review.Target {
		return errChanged
	}
	if err := checkCopy(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return errChanged
	}
	if err := dir.Remove(path.Base(name)); err != nil {
		return errors.New("版本已归档，无法移除冲突副本。")
	}
	return nil
}
