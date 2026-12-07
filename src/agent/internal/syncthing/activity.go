package syncthing

import (
	"context"
	"strconv"
	"time"

	"golang.org/x/mod/semver"
)

type FileEvent struct {
	ID     int
	At     time.Time
	Space  string
	Path   string
	Action string
}

type DeviceConnectionEvent struct {
	Device        string
	At            time.Time
	EngineVersion string
}

type ActivityBatch struct {
	Files       []FileEvent
	Connections []DeviceConnectionEvent
}

type ActivityReader func(context.Context, int64, int) (int64, int, ActivityBatch, error)

// CaptureActivity copies the engine connection while the manager is locked.
// The long poll runs without holding up other node operations.
func (m *Manager) CaptureActivity() ActivityReader {
	if m.cmd == nil || m.client == nil {
		return func(_ context.Context, engine int64, after int) (int64, int, ActivityBatch, error) {
			return engine, after, ActivityBatch{}, errUnavailable
		}
	}
	api, current, done := m.engineAPI, m.started.UnixNano(), m.done
	return func(ctx context.Context, engine int64, after int) (int64, int, ActivityBatch, error) {
		select {
		case <-done:
			return engine, after, ActivityBatch{}, errUnavailable
		default:
			return api.activity(ctx, current, engine, after)
		}
	}
}

func (api engineAPI) activity(ctx context.Context, current, engine int64, after int) (int64, int, ActivityBatch, error) {
	if engine != current {
		after = 0
	}
	var items []struct {
		ID   int
		Time time.Time
		Type string
		Data struct {
			Folder, Item, Path, Type, Action string
			ID, ClientName, ClientVersion    string
			Error                            *string
		}
	}
	if err := api.rest(ctx, "GET", "events?events=LocalChangeDetected,ItemFinished,DeviceConnected&timeout=1&limit=256&since="+strconv.Itoa(after), nil, &items); err != nil {
		return engine, after, ActivityBatch{}, err
	}
	var result ActivityBatch
	// The filtered subscription starts with the first request. Seed metadata
	// once for peers already connected before it was opened.
	if engine != current {
		if snapshot, err := api.connections(ctx); err == nil {
			for id, peer := range snapshot.Connections {
				if peer.Connected {
					started := peer.mainConnection().StartedAt
					for _, connection := range peer.Secondary {
						if connection.StartedAt.After(started) {
							started = connection.StartedAt
						}
					}
					result.addConnection(id, started, peer.ClientVersion)
				}
			}
		}
	}
	for _, event := range items {
		after = max(after, event.ID)
		if event.Type == "DeviceConnected" {
			version := ""
			if event.Data.ClientName == "syncthing" {
				version = event.Data.ClientVersion
			}
			result.addConnection(event.Data.ID, event.Time, version)
			continue
		}
		if event.Data.Type != "file" || event.Data.Folder == "" {
			continue
		}
		name, action := event.Data.Path, "change"
		if event.Type == "ItemFinished" {
			name, action = event.Data.Item, "applied"
			if event.Data.Error != nil && *event.Data.Error != "" {
				action = "failed"
			}
		} else {
			switch event.Data.Action {
			case "added", "modified", "deleted":
				action = event.Data.Action
			}
		}
		result.Files = append(result.Files, FileEvent{event.ID, event.Time, event.Data.Folder, name, action})
	}
	return current, after, result, nil
}

func (batch *ActivityBatch) addConnection(id string, at time.Time, version string) {
	device, err := normalizeDeviceID(id)
	if err != nil || at.IsZero() {
		return
	}
	if len(version) > 128 || !semver.IsValid(version) {
		version = ""
	}
	batch.Connections = append(batch.Connections, DeviceConnectionEvent{Device: device, At: at, EngineVersion: version})
}
