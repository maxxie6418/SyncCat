package webadmin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"
)

// Inspect only the selected snapshot. Restic output is streamed and never
// exposed directly: it contains host paths and other repository metadata.
func (b *Backups) snapshotHasFile(ctx context.Context, repo string, env []string, task backupTask, id, source, name string) (bool, error) {
	if data, e := hex.DecodeString(id); e != nil || len(data) != 32 {
		return false, errBackup
	}
	if _, err := relativePath(name, false); err != nil {
		return false, errPath
	}
	items, err := b.snapshots(ctx, repo, env, task)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		target := path.Join("/", filepath.ToSlash(source), name)
		reader, writer := io.Pipe()
		defer reader.Close()
		go func() { writer.CloseWithError(b.run(ctx, repo, env, writer, "ls", "--json", id, target)) }()
		dec := json.NewDecoder(reader)
		found := false
		for {
			var node struct{ Path, Type string }
			err := dec.Decode(&node)
			if err == io.EOF {
				return found, nil
			}
			if err != nil {
				return false, errBackup
			}
			if node.Path == target && node.Type == "file" {
				found = true
			}
		}
	}
	return false, errBackup
}

func (c *Console) backupFile(w http.ResponseWriter, r *http.Request) {
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	query := r.URL.Query()
	name, err := relativePath(query.Get("path"), false)
	if err != nil {
		consoleError(w, http.StatusBadRequest, errPath)
		return
	}
	var source string
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) { source = root.Name() })
	if source == "" {
		return
	}
	b.mu.Lock()
	index := b.index(query.Get("id"))
	if index < 0 || b.tasks[index].Space != query.Get("space") {
		b.mu.Unlock()
		consoleError(w, http.StatusNotFound, errBackup)
		return
	}
	task := b.tasks[index]
	b.mu.Unlock()
	if !b.fileCheck.TryLock() {
		consoleError(w, http.StatusConflict, errBackupBusy)
		return
	}
	defer b.fileCheck.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	repo, env, err := b.repository(ctx, task, false)
	if err == nil {
		found, e := b.snapshotHasFile(ctx, repo, env, task, query.Get("snapshot"), source, name)
		if e == nil {
			writeJSON(w, http.StatusOK, map[string]bool{"found": found})
			return
		}
	}
	consoleError(w, http.StatusServiceUnavailable, errBackup)
}
