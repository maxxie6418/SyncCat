package syncthing

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

type FileEvent struct {
	Local  bool
	ID     int
	At     time.Time
	Space  string
	Path   string
	Action string
	Device string
}

type DeviceConnectionEvent struct {
	Device        string
	At            time.Time
	EngineVersion string
}

type ActivityBatch struct {
	IndexHints  []IndexHint
	Progress    []ProgressEvent
	Gap         bool
	Check       func(context.Context, string, string) ProgressEvent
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
	signals := m.signals
	api, current, done, localDevice := m.engineAPI, m.started.UnixNano(), m.done, m.device
	return func(ctx context.Context, engine int64, after int) (int64, int, ActivityBatch, error) {
		select {
		case <-done:
			return engine, after, ActivityBatch{}, errUnavailable
		default:
			return api.activity(ctx, current, engine, after, localDevice, signals)
		}
	}
}

func (api engineAPI) activity(ctx context.Context, current, engine int64, after int, localDevice string, signals *liveSignals) (int64, int, ActivityBatch, error) {
	if engine != current {
		after = 0
	}
	var items []struct {
		ID   int
		Time time.Time
		Type string
		Data struct {
			CompletionData
			Device                           string
			Folder, Item, Path, Type, Action string
			ID, ClientName, ClientVersion    string
			ModifiedBy                       string
			Current, Total                   int64
			Rate                             float64
			From, To                         string
			Error                            *string
		}
	}
	if err := api.rest(ctx, "GET", "events?events=LocalChangeDetected,RemoteChangeDetected,ItemFinished,DeviceConnected,DeviceDisconnected,FolderCompletion,FolderScanProgress,FolderWatchStateChanged,RemoteIndexUpdated,DeviceDiscovered,ListenAddressesChanged&timeout=1&since="+strconv.Itoa(after), nil, &items); err != nil {
		return engine, after, ActivityBatch{}, err
	}
	result := ActivityBatch{Check: api.checkProgress, Gap: engine != current}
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
	var modifiers map[string]string
	for _, event := range items {
		if event.ID != after+1 {
			result.Gap = true
		}
		after = max(after, event.ID)
		d := event.Data
		switch event.Type {
		case "RemoteIndexUpdated":
			result.hint(d.Folder, d.Device)
			continue
		case "FolderScanProgress", "FolderWatchStateChanged", "DeviceDiscovered", "ListenAddressesChanged":
			signals.observe(event.Type, event.Time, d.Folder, d.Device, d.From, d.To, ScanSample{Current: d.Current, Total: d.Total, Rate: d.Rate})
			continue
		}
		if event.Type == "DeviceDisconnected" {
			result.Progress = append(result.Progress, ProgressEvent{Device: event.Data.ID, At: event.Time, State: "interrupted"})
			continue
		}
		if event.Type == "FolderCompletion" {
			d := event.Data
			if d.Folder != "" && d.Device != "" && d.Device != localDevice {
				result.Progress = append(result.Progress, ProgressEvent{Space: d.Folder, Device: d.Device, At: event.Time, CompletionData: d.CompletionData, State: d.progressState()})
			}
			continue
		}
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
		name, action, device := event.Data.Path, "change", localDevice
		if event.Type == "ItemFinished" {
			name, action = event.Data.Item, "applied"
			if event.Data.Error != nil && *event.Data.Error != "" {
				// A stopped pull can resume. Consume its event without recording
				// either a failed file or a completed transfer.
				if waitingForSource(*event.Data.Error) {
					continue
				}
				action = "failed"
			}
		} else {
			switch event.Data.Action {
			case "added", "modified", "deleted":
				action = event.Data.Action
			}
			if event.Type == "RemoteChangeDetected" {
				if modifiers == nil {
					modifiers = api.activityModifiers(ctx)
				}
				device = modifiers[event.Data.ModifiedBy]
			}
		}
		result.Files = append(result.Files, FileEvent{
			Local: event.Type == "LocalChangeDetected", ID: event.ID, At: event.Time, Space: event.Data.Folder, Path: filepath.ToSlash(name), Action: action, Device: device,
		})
	}
	return current, after, result, nil
}

// RemoteChangeDetected carries a short modifier ID. Resolve it only when it
// uniquely names a configured device. This is not a report of remote delivery.
func (api engineAPI) activityModifiers(ctx context.Context) map[string]string {
	modifiers := make(map[string]string)
	var devices []deviceConfig
	if api.rest(ctx, "GET", "config/devices", nil, &devices) != nil {
		return modifiers
	}
	for _, device := range devices {
		short, _, full := strings.Cut(device.ID, "-")
		if !full || len(short) != 7 {
			continue
		}
		if _, exists := modifiers[short]; exists {
			modifiers[short] = ""
		} else {
			modifiers[short] = device.ID
		}
	}
	return modifiers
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
