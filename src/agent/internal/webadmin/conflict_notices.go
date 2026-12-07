package webadmin

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"time"

	"synccat/agent/internal/syncthing"
)

type ConflictNotices struct {
	Items   []activityEntry `json:"items"`
	Partial bool            `json:"partial"`
}

func (c *Console) RecentConflicts(ctx context.Context, web bool) (ConflictNotices, error) {
	result := ConflictNotices{Items: []activityEntry{}}
	recent, err := c.Activity.Query(ctx, ActivityQuery{Action: "conflict-detected", From: time.Now().Add(-activityDays * 24 * time.Hour).UnixMilli()}, false)
	if err != nil {
		return result, err
	}
	result.Partial = recent.Next != 0
	roots := make(map[string]*os.Root)
	defer func() {
		for _, root := range roots {
			if root != nil {
				root.Close()
			}
		}
	}()
	seen := make(map[[2]string]struct{})
	for _, candidate := range recent.Items {
		if ctx.Err() != nil {
			result.Partial = true
			break
		}
		key := [2]string{candidate.Space, candidate.Path}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		name, err := relativePath(candidate.Path, false)
		if err != nil || !conflictPattern.MatchString(path.Base(name)) {
			continue
		}
		root, opened := roots[candidate.Space]
		if !opened {
			if web {
				root, _ = c.spaceRoot(ctx, candidate.Space)
			} else if value, err := c.Manager.Action(ctx, syncthing.Request{Action: "space_path", ID: candidate.Space}); err == nil {
				if location, ok := value.(string); ok {
					root, _ = os.OpenRoot(location)
				}
			}
			roots[candidate.Space] = root
		}
		if root == nil {
			result.Partial = true
			continue
		}
		dir, err := openDirectory(root, path.Dir(name))
		if err != nil {
			continue
		}
		info, err := dir.Lstat(path.Base(name))
		dir.Close()
		if err == nil && info.Mode().IsRegular() {
			result.Items = append(result.Items, candidate)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			result.Partial = true
		}
	}
	return result, nil
}

func (c *Console) conflictNotices(w http.ResponseWriter, r *http.Request) {
	c.withManager(w, r, func(ctx context.Context) {
		result, err := c.RecentConflicts(ctx, true)
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}
