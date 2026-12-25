package webadmin

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"time"

	"synccat/agent/internal/syncthing"
)

// Only enrich small local bursts. Never scan a directory or ask the engine
// for each file. An unavailable root, busy manager or missing birth time is OK.
func (c *Console) markRecentCreates(ctx context.Context, files []syncthing.FileEvent) {
	if len(files) > 16 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	roots := map[string]*os.Root{}
	for i := range files {
		f := &files[i]
		if !f.Local || f.Action != "modified" || ctx.Err() != nil {
			continue
		}
		name, err := relativePath(f.Path, false)
		if err != nil {
			continue
		}
		root, ok := roots[f.Space]
		if !ok {
			if len(roots) >= 2 {
				continue
			}
			root = c.activityRoot(ctx, f.Space)
			roots[f.Space] = root
			if root != nil {
				defer root.Close()
			}
		}
		if root != nil && recentlyCreated(root, name, f.At) {
			f.Action = "recent-create"
		}
	}
}

func (c *Console) activityRoot(ctx context.Context, space string) *os.Root {
	select {
	case c.Gate <- struct{}{}:
		defer func() { <-c.Gate }()
	default:
		return nil
	}
	if !c.Activity.desktop {
		mode, err := c.accessMode(ctx, space)
		if err != nil || (mode != "read" && mode != "write") {
			return nil
		}
		root, _ := c.spaceRoot(ctx, space)
		return root
	}
	value, err := c.Manager.Action(ctx, syncthing.Request{Action: "space_path", ID: space})
	location, ok := value.(string)
	if err != nil || !ok || !filepath.IsAbs(location) {
		return nil
	}
	root, _ := os.OpenRoot(location)
	return root
}

func recentlyCreated(root *os.Root, name string, at time.Time) bool {
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return false
	}
	defer dir.Close()
	file, info, err := openRegular(dir, path.Base(name))
	if err != nil {
		return false
	}
	defer file.Close()
	created := creationTime(file, info)
	age := at.UnixMilli() - created
	return created > 0 && age >= 0 && age <= 60000
}
