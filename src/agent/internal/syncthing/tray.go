package syncthing

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"synccat/agent/internal/observe"
)

type TrayState struct {
	Snapshot
	ResidentMemoryBytes *uint64        `json:"residentMemoryBytes,omitempty"`
	Queue               []TrayTask     `json:"queue"`
	Recent              []TrayTransfer `json:"recent"`
}

type TrayTask struct {
	Space string `json:"space"`
	Path  string `json:"path,omitempty"`
	State string `json:"state"`
}

type TrayTransfer struct {
	Space string    `json:"space"`
	Path  string    `json:"path"`
	At    time.Time `json:"at"`
}

func (m *Manager) TrayState(ctx context.Context) (TrayState, error) {
	state := TrayState{Snapshot: m.Snapshot(ctx), Queue: []TrayTask{}}
	if state.State != "ready" {
		return state, nil
	}
	var workingSet uint64
	for _, pid := range []int{os.Getppid(), os.Getpid(), m.cmd.Process.Pid} {
		usage := observe.ProcessUsage(pid)
		if usage == nil || usage.WorkingSetBytes == nil {
			workingSet = 0
			break
		}
		workingSet += *usage.WorkingSetBytes
	}
	if workingSet > 0 {
		state.ResidentMemoryBytes = &workingSet
	}
	state.Spaces = slices.DeleteFunc(state.Spaces, func(space Space) bool { return space.MarkerName == pendingMarker })
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	// The need endpoint can be expensive on large folders. Only sample folders
	// with work while the tray is open, putting active transfers first.
	remaining := 4
	for _, active := range []bool{true, false} {
		for _, space := range state.Spaces {
			if space.Paused || space.Issue != "" || (space.State == "syncing") != active {
				continue
			}
			waiting := space.State == "sync-waiting" || space.State == "sync-preparing"
			needsFiles := space.needItems > 0 && space.Mode != "sendonly"
			if !active && !waiting && !needsFiles {
				continue
			}
			var files []TrayTask
			if remaining > 0 && ctx.Err() == nil && (needsFiles || active && space.Mode != "sendonly") {
				remaining--
				files = m.trayFiles(ctx, space.ID)
			}
			if len(files) == 0 {
				status := "sync-waiting"
				if active || space.State == "sync-preparing" {
					status = space.State
				}
				files = []TrayTask{{Space: space.ID, State: status}}
			}
			state.Queue = append(state.Queue, files...)
		}
	}
	return state, nil
}

func (m *Manager) trayFiles(ctx context.Context, space string) []TrayTask {
	type file struct{ Name string }
	var need struct{ Progress, Queued, Rest []file }
	if err := m.rest(ctx, "GET", "db/need?perpage=12&folder="+url.QueryEscape(space), nil, &need); err != nil {
		return nil
	}
	var tasks []TrayTask
	seen := make(map[string]bool)
	for i, files := range [][]file{need.Progress, need.Queued, need.Rest} {
		status := "sync-waiting"
		if i == 0 {
			status = "syncing"
		}
		for _, file := range files {
			if file.Name != "." && fs.ValidPath(file.Name) && filepath.IsLocal(filepath.FromSlash(file.Name)) && !seen[file.Name] {
				seen[file.Name] = true
				tasks = append(tasks, TrayTask{Space: space, Path: file.Name, State: status})
			}
		}
	}
	return tasks
}
