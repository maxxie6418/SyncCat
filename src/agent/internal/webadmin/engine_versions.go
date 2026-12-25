package webadmin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"synccat/agent/internal/syncthing"
)

func (c *Console) engineVersions(ctx context.Context, space string) ([]versionEntry, syncthing.Versioning, error) {
	policy, err := c.Manager.Versioning(ctx, space)
	if err != nil || policy.Type == "" {
		return nil, policy, err
	}
	if policy.FSPath != "" {
		archive, e := c.Manager.OpenArchiveDirectory(ctx, space, policy, false)
		if e != nil {
			return nil, policy, e
		}
		archive.Close()
	}
	items, err := c.Manager.FileVersions(ctx, space)
	if err != nil {
		return nil, policy, err
	}
	var out []versionEntry
	for name, versions := range items {
		if _, err := relativePath(name, false); err != nil {
			continue
		}
		for _, v := range versions {
			sum := sha256.Sum256([]byte(space + "\x00" + name + "\x00" + v.VersionTime.UTC().Format(time.RFC3339Nano)))
			out = append(out, versionEntry{"engine-" + hex.EncodeToString(sum[:16]), space, name, "sync", v.Size, v.ModTime.UnixMilli(), v.VersionTime.UnixMilli()})
		}
	}
	return out, policy, nil
}

func (c *Console) openEngineVersion(ctx context.Context, root *os.Root, space, id string) (*os.File, fs.FileInfo, versionEntry, error) {
	items, policy, err := c.engineVersions(ctx, space)
	if err != nil {
		return nil, nil, versionEntry{}, err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		dir := root
		location := ".stversions"
		if policy.FSPath != "" {
			dir, err = c.Manager.OpenArchiveDirectory(ctx, space, policy, false)
			if err != nil {
				return nil, nil, item, err
			}
			defer dir.Close()
			location = "."
		}
		archive, err := openDirectory(dir, path.Join(location, path.Dir(item.Path)))
		if err != nil {
			return nil, nil, item, err
		}
		defer archive.Close()
		name := path.Base(item.Path)
		ext := path.Ext(name)
		tag := time.UnixMilli(item.ArchivedAt).In(time.Local).Format("20060102-150405")
		for _, candidate := range []string{strings.TrimSuffix(name, ext) + "~" + tag + ext, name + "~" + tag, name} {
			file, info, err := openRegular(archive, candidate)
			if err != nil {
				continue
			}
			if info.ModTime().Truncate(time.Second).UnixMilli() == item.ModifiedAt && info.Size() == item.Size {
				return file, info, item, nil
			}
			file.Close()
		}
	}
	return nil, nil, versionEntry{}, errPath
}

func (c *Console) versionsPolicy(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Count int `json:"count"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	c.withSpace(w, r, func(ctx context.Context, space string, _ *os.Root) {
		if !c.mayWrite(ctx, w, space) {
			return
		}
		if err := c.Manager.SetSimpleVersioning(ctx, space, input.Count); err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, input)
	})
}

func policyInfo(policy syncthing.Versioning) (string, int, bool) {
	count, _ := strconv.Atoi(policy.Params["keep"])
	if count == 0 && policy.Type == "simple" {
		count = 5
	}
	return policy.Type, count, policy.CanEdit()
}
