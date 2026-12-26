package syncthing

import (
	"context"
	"os"
	"slices"
	"time"

	"synccat/agent/internal/observe"
)

type TrayState struct {
	Snapshot
	ServiceMemoryBytes *uint64        `json:"serviceMemoryBytes,omitempty"`
	Queue              []TrayTask     `json:"queue"`
	Recent             []TrayTransfer `json:"recent"`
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
	agent := observe.PrivateWorkingSetBytes(os.Getpid())
	engine := observe.PrivateWorkingSetBytes(m.cmd.Process.Pid)
	if agent != nil && engine != nil {
		bytes := *agent + *engine
		state.ServiceMemoryBytes = &bytes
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
			waiting := space.State == "sync-waiting" || space.State == "sync-preparing" || space.State == sourceWaiting
			needsFiles := space.needItems > 0 && space.Mode != "sendonly"
			if !active && !waiting && !needsFiles {
				continue
			}
			var files []TrayTask
			if remaining > 0 && ctx.Err() == nil && (needsFiles || active && space.Mode != "sendonly") {
				remaining--
				files = m.trayFiles(ctx, space)
			}
			if len(files) == 0 {
				status := "sync-waiting"
				if active || space.State == "sync-preparing" || space.State == sourceWaiting {
					status = space.State
				}
				files = []TrayTask{{Space: space.ID, State: status}}
			}
			state.Queue = append(state.Queue, files...)
		}
	}
	return state, nil
}

func (m *Manager) trayFiles(ctx context.Context, space Space) []TrayTask {
	need, err := m.need(ctx, space.ID)
	if err != nil {
		return nil
	}
	var tasks []TrayTask
	for _, file := range need.receiveTasks(space, false) {
		tasks = append(tasks, TrayTask{Space: file.Space, Path: file.Path, State: file.State})
	}
	return tasks
}
