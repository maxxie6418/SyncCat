package webadmin

import (
	"context"
	"net/http"
	"os"
	"path"
	"time"

	"synccat/agent/internal/syncthing"
)

func (c *Console) getAvailability(w http.ResponseWriter, r *http.Request) {
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		result, err := c.fileAvailability(ctx, root, space, r.URL.Query().Get("path"))
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, result)
	})
}

func (c *Console) fileAvailability(ctx context.Context, root *os.Root, space, relative string) (syncthing.FileAvailability, error) {
	var empty syncthing.FileAvailability
	name, err := relativePath(relative, false)
	if err != nil {
		return empty, errPath
	}
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return empty, errPath
	}
	defer dir.Close()
	file, info, err := openRegular(dir, path.Base(name))
	if err != nil {
		return empty, errPath
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result := c.Manager.FileAvailability(ctx, space, name, info)
	current, err := dir.Lstat(path.Base(name))
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return empty, errPath
	}
	return result, nil
}
