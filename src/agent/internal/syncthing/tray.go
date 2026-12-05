package syncthing

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"synccat/agent/internal/observe"
)

type TrayState struct {
	Snapshot
	ResidentMemoryBytes *uint64        `json:"residentMemoryBytes,omitempty"`
	Recent              []TrayTransfer `json:"recent"`
}

type TrayTransfer struct {
	Space string    `json:"space"`
	Path  string    `json:"path"`
	At    time.Time `json:"at"`
}

func (m *Manager) TrayState(ctx context.Context) (TrayState, error) {
	state := TrayState{Snapshot: m.Snapshot(ctx), Recent: []TrayTransfer{}}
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
	spaces := make(map[string]bool, len(state.Spaces))
	for _, space := range state.Spaces {
		spaces[space.ID] = space.MarkerName != pendingMarker
	}
	if len(spaces) == 0 {
		return state, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	// Read recent receive completions directly from the engine. The tray does not
	// keep a file history running in the background.
	_, _, events, err := m.FileEvents(ctx, 0, 0)
	if err != nil {
		return state, nil
	}
	cutoff := time.Now().Add(-10 * time.Minute)
	for _, event := range slices.Backward(events) {
		if event.Action == "applied" && event.At.After(cutoff) && spaces[event.Space] && filepath.IsLocal(filepath.FromSlash(event.Path)) {
			state.Recent = append(state.Recent, TrayTransfer{Space: event.Space, Path: event.Path, At: event.At})
			if len(state.Recent) == 8 {
				break
			}
		}
	}
	return state, nil
}
