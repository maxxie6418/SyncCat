package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"synccat/agent/internal/observe"

	"tailscale.com/atomicfile"
)

type TrayState struct {
	Snapshot
	PausedByTray        bool           `json:"pausedByTray"`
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
	paused, err := m.trayPausedSpaces()
	if err != nil {
		return state, err
	}
	spaces := make(map[string]bool, len(state.Spaces))
	for _, space := range state.Spaces {
		spaces[space.ID] = space.MarkerName != pendingMarker
		state.PausedByTray = state.PausedByTray || (space.Paused && spaces[space.ID] && slices.Contains(paused, space.ID))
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

func (m *Manager) trayPausePath() string { return filepath.Join(m.root, "tray-paused-spaces.json") }

func (m *Manager) trayPausedSpaces() ([]string, error) {
	raw, err := os.ReadFile(m.trayPausePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var ids []string
	if err != nil || json.Unmarshal(raw, &ids) != nil {
		return nil, errors.New("无法读取托盘暂停记录。")
	}
	return ids, nil
}

func (m *Manager) saveTrayPausedSpaces(ids []string) error {
	if len(ids) == 0 {
		if err := os.Remove(m.trayPausePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法清除托盘暂停记录。")
		}
		return nil
	}
	record, err := json.Marshal(ids)
	if err != nil || atomicfile.WriteFile(m.trayPausePath(), record, 0600) != nil {
		return errors.New("无法保留托盘暂停记录。")
	}
	return nil
}

func (m *Manager) forgetTrayPause(id string) error {
	ids, err := m.trayPausedSpaces()
	if err != nil {
		return err
	}
	if index := slices.Index(ids, id); index >= 0 {
		return m.saveTrayPausedSpaces(slices.Delete(ids, index, index+1))
	}
	return nil
}

// Keep a record before editing Syncthing so a timeout, engine restart or app
// update can still be followed by a resume of only the spaces paused here.
// The desktop agent serializes all caller mutations through its manager gate.
func (m *Manager) SetTrayPaused(ctx context.Context, pause bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if state, _ := m.status(ctx); state != "ready" {
		return errUnavailable
	}
	return m.setTrayPaused(ctx, pause)
}

func (m *Manager) setTrayPaused(ctx context.Context, pause bool) error {
	owned, err := m.trayPausedSpaces()
	if err != nil {
		return err
	}
	var folders []map[string]json.RawMessage
	if err := m.rest(ctx, "GET", "config/folders", nil, &folders); err != nil {
		return err
	}
	var keep []string
	changed := false
	for _, folder := range folders {
		var id, marker string
		var paused bool
		if json.Unmarshal(folder["id"], &id) != nil || id == "" || json.Unmarshal(folder["paused"], &paused) != nil {
			return errors.New("无法核对空间的暂停状态。")
		}
		_ = json.Unmarshal(folder["markerName"], &marker)
		if marker == pendingMarker {
			continue
		}
		tracked := slices.Contains(owned, id)
		if pause && (!paused || tracked) {
			keep = append(keep, id)
		}
		if pause && !paused {
			folder["paused"] = json.RawMessage("true")
			changed = true
		} else if !pause && paused && tracked {
			folder["paused"] = json.RawMessage("false")
			changed = true
		}
	}
	if pause && changed {
		if err := m.saveTrayPausedSpaces(keep); err != nil {
			return err
		}
	}
	if changed {
		if err := m.rest(ctx, "PUT", "config/folders", folders, nil); err != nil {
			return err
		}
	}
	if !pause {
		return m.saveTrayPausedSpaces(nil)
	}
	return nil
}
