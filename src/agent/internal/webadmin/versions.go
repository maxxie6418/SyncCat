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
	if !filepath.IsAbs(c.State) {
		return nil, errPath
	}
	state, err := os.OpenRoot(c.State)
	if err != nil {
		return nil, errPath
	}
	defer state.Close()
	const dir = "web-file-versions"
	if err := state.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, errPath
	}
	return openDirectory(state, dir)
}

func (c *Console) operationRoot(ctx context.Context, space string) (*os.Root, error) {
	release, err := c.lockRecoveryEngine(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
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

type recoveryReader struct {
	ctx    context.Context
	source io.Reader
}

func (r recoveryReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p)
}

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
	written, copyErr := io.Copy(copyFile, recoveryReader{ctx, file})
	if written != info.Size() && copyErr == nil {
		copyErr = io.ErrUnexpectedEOF
	}
	syncErr := copyFile.Sync()
	closeErr := copyFile.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = root.Remove(id + ".data")
		return err
	}
	metadata, err := root.OpenFile(id+".json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = root.Remove(id + ".data")
		return err
	}
	_, writeErr := metadata.Write(data)
	syncErr = metadata.Sync()
	closeErr = metadata.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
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
	file, info, err := openRegular(root, id+".json")
	if err != nil {
		return version, errPath
	}
	defer file.Close()
	if info.Size() > 64<<10 {
		return version, errPath
	}
	data, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
	if err != nil || len(data) > 64<<10 || json.Unmarshal(data, &version) != nil || version.ID != id || version.Space != space {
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
	output, err := c.recoveryListing(r.Context(), authorized, space, view, engine, policy, writable, engineError)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, output)
}

// Shared listing runs outside the Web command gate. All engine reads and
// permission checks are made by the caller before the directory traversal.
func (c *Console) recoveryListing(ctx context.Context, authorized *os.Root, space, view string, engine []versionEntry, policy syncthing.Versioning, writable, engineError bool) (map[string]any, error) {
	if view == "conflicts" {
		items := conflicts(ctx, authorized)
		return map[string]any{"conflicts": items}, ctx.Err()
	}
	root, err := c.archiveRoot()
	if err != nil {
		return nil, errors.New("版本存储不可用。")
	}
	defer root.Close()
	roots := []*os.Root{root}
	if c.Manager != nil && c.Manager.UsesManagedArchive(space, policy) {
		if active, e := c.Manager.OpenArchiveDirectory(ctx, space, policy, true); e == nil {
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
			return nil, errors.New("无法读取版本清单。")
		}

		for _, entry := range entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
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
		found = conflicts(ctx, authorized)
	}
	kind, count, editable := policyInfo(policy)
	return map[string]any{"versions": items, "conflicts": found, "policy": kind,
		"keep": count, "writable": writable, "policyEditable": writable && editable && !engineError, "engineError": engineError}, ctx.Err()
}

func (c *Console) openVersion(ctx context.Context, root *os.Root, space, id string) (*os.File, fs.FileInfo, versionEntry, error) {
	release, err := c.lockRecoveryEngine(ctx)
	if err != nil {
		return nil, nil, versionEntry{}, err
	}
	defer release()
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
	if err == nil && info.Size() != version.Size {
		file.Close()
		return nil, nil, version, errChanged
	}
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
		if input.Target != "" {
			if _, err := relativePath(input.Target, false); err != nil {
				consoleError(w, http.StatusBadRequest, errPath)
				return
			}
		}
		result, err := c.commitRestore(ctx, dest, space, input.ID, input.Target, input.Review)
		if err != nil {
			consoleError(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func (c *Console) commitRestore(ctx context.Context, dest *os.Root, space, id, target string, review recoveryReview) (map[string]any, error) {
	if review.Source == "" || review.Target == "" {
		return nil, errChanged
	}
	file, _, version, err := c.openVersion(ctx, dest, space, id)
	if err != nil {
		return nil, errChanged
	}
	defer file.Close()
	var created []versionEntry
	ctx = context.WithValue(ctx, createdArchivesKey{}, &created)
	if target != "" {
		version.Path, err = relativePath(target, false)
		if err != nil {
			return nil, errPath
		}
		review.Target = missingTarget
		err = c.replaceReviewed(ctx, dest, space, version.Path, file, review, "restore", nil)
	} else {
		err = c.restoreFile(ctx, dest, space, version.Path, file, review)
	}
	if err != nil {
		return nil, err
	}
	c.logFileAction(ctx, space, version.Path, "restore")
	return map[string]any{"path": version.Path, "archives": created}, nil
}

func (c *Console) restoreFile(ctx context.Context, dest *os.Root, space, name string, file *os.File, review recoveryReview) error {
	if tag, err := recoveryTag(file); err != nil || tag != review.Source {
		return errChanged
	}
	if review.Target == missingTarget && path.Dir(name) != "." {
		// Walk each component without following links, including when the
		// original parent was removed after the version was archived.
		dir, err := dest.OpenRoot(".")
		if err != nil {
			return errPath
		}
		for _, part := range strings.Split(path.Dir(name), "/") {
			if err = dir.Mkdir(part, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				dir.Close()
				return errPath
			}
			next, e := openDirectory(dir, part)
			dir.Close()
			if e != nil {
				return errPath
			}
			dir = next
		}
		dir.Close()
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
		result, err := c.commitConflict(ctx, root, space, name, original, input.Keep, input.Review)
		if err != nil {
			consoleError(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func (c *Console) commitConflict(ctx context.Context, root *os.Root, space, name, original, keep string, review recoveryReview) (map[string]any, error) {
	if review.Source == "" || review.Target == "" {
		return nil, errChanged
	}
	if keep != "original" && keep != "conflict" {
		return nil, errPath
	}
	var created []versionEntry
	ctx = context.WithValue(ctx, createdArchivesKey{}, &created)
	if err := c.resolveReviewedConflict(ctx, root, space, name, original, keep, review); err != nil {
		return nil, err
	}
	c.logFileAction(ctx, space, original, "conflict")
	return map[string]any{"path": original, "archives": created}, nil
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
	if err := ctx.Err(); err != nil {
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
