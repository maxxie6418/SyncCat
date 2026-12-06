package syncthing

import (
	"context"
	"strconv"
	"time"
)

type FileEvent struct {
	ID     int
	At     time.Time
	Space  string
	Path   string
	Action string
}

type FileEventReader func(context.Context, int64, int) (int64, int, []FileEvent, error)

// FileEvents reads a bounded batch for the current engine generation. Engine
// error text never leaves this adapter because it may contain absolute paths.
func (m *Manager) FileEvents(ctx context.Context, engine int64, after int) (int64, int, []FileEvent, error) {
	return m.CaptureFileEvents()(ctx, engine, after)
}

// CaptureFileEvents copies the engine connection while the manager is locked.
// The long poll runs without holding up other node operations.
func (m *Manager) CaptureFileEvents() FileEventReader {
	if m.cmd == nil || m.client == nil {
		return func(_ context.Context, engine int64, after int) (int64, int, []FileEvent, error) {
			return engine, after, nil, errUnavailable
		}
	}
	api, current, done := m.engineAPI, m.started.UnixNano(), m.done
	return func(ctx context.Context, engine int64, after int) (int64, int, []FileEvent, error) {
		select {
		case <-done:
			return engine, after, nil, errUnavailable
		default:
			return api.fileEvents(ctx, current, engine, after)
		}
	}
}

func (api engineAPI) fileEvents(ctx context.Context, current, engine int64, after int) (int64, int, []FileEvent, error) {
	if engine != current {
		after = 0
	}
	var items []struct {
		ID   int
		Time time.Time
		Type string
		Data struct {
			Folder, Item, Path, Type, Action string
			Error                            *string
		}
	}
	if err := api.rest(ctx, "GET", "events?events=LocalChangeDetected,ItemFinished&timeout=1&limit=256&since="+strconv.Itoa(after), nil, &items); err != nil {
		return engine, after, nil, err
	}
	result := make([]FileEvent, 0, len(items))
	for _, event := range items {
		after = max(after, event.ID)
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
		result = append(result, FileEvent{event.ID, event.Time, event.Data.Folder, name, action})
	}
	return current, after, result, nil
}
