package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"tailscale.com/atomicfile"
)

func (m *Manager) transferPausePath() string { return filepath.Join(m.root, "tray-paused-spaces.json") }

func (m *Manager) transferPausedSpaces() ([]string, error) {
	raw, err := os.ReadFile(m.transferPausePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var ids []string
	if err != nil || json.Unmarshal(raw, &ids) != nil {
		return nil, errors.New("无法读取传输暂停记录。")
	}
	return ids, nil
}

func (m *Manager) transferPaused(spaces []Space) bool {
	owned, err := m.transferPausedSpaces()
	return err == nil && slices.ContainsFunc(spaces, func(space Space) bool {
		return space.Paused && space.MarkerName != pendingMarker && slices.Contains(owned, space.ID)
	})
}

// Do not start a new memory transfer while the operator has suspended all
// transfers. An unreadable pause record cannot establish permission.
func (m *Manager) ProbePermitted() bool {
	owned, err := m.transferPausedSpaces()
	return err == nil && len(owned) == 0
}

func (m *Manager) saveTransferPausedSpaces(ids []string) error {
	if len(ids) == 0 {
		if err := os.Remove(m.transferPausePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法清除传输暂停记录。")
		}
		return nil
	}
	record, err := json.Marshal(ids)
	if err != nil || atomicfile.WriteFile(m.transferPausePath(), record, 0600) != nil {
		return errors.New("无法保留传输暂停记录。")
	}
	return nil
}

func (m *Manager) forgetTransferPause(id string) error {
	ids, err := m.transferPausedSpaces()
	if err != nil {
		return err
	}
	if index := slices.Index(ids, id); index >= 0 {
		return m.saveTransferPausedSpaces(slices.Delete(ids, index, index+1))
	}
	return nil
}

// Keep a record before editing Syncthing so readers can resume just the
// spaces paused by this action, including after a restart or partial request.
// Both desktop and Web serialize mutations through their manager gate.
func (m *Manager) setTransferPaused(ctx context.Context, pause bool) error {
	owned, err := m.transferPausedSpaces()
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
		if err := m.saveTransferPausedSpaces(keep); err != nil {
			return err
		}
	}
	if changed {
		if err := m.rest(ctx, "PUT", "config/folders", folders, nil); err != nil {
			return err
		}
	}
	if !pause {
		return m.saveTransferPausedSpaces(nil)
	}
	return nil
}
