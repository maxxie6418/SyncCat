package syncthing

import (
	"context"
	"errors"
	"net/url"
	"time"
)

// PrepareUpdate checks both incoming work and connected peers' outgoing work.
// The agent serializes this request with configuration and scan operations.
func (m *Manager) PrepareUpdate(ctx context.Context) (bool, error) {
	if m.cmd == nil {
		return true, nil
	}
	select {
	case <-m.done:
		return true, nil
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if state, _ := m.status(ctx); state != "ready" {
		return false, nil
	}
	folders, err := m.spaces(ctx, false)
	if err != nil {
		return false, err
	}
	connections, err := m.connections(ctx)
	if err != nil || connections.Connections == nil {
		return false, errors.New("暂时无法核对同步连接")
	}
	for _, folder := range folders {
		if folder.Paused {
			continue
		}
		if scan := m.scans[folder.ID]; scan != nil {
			select {
			case <-scan.done:
			default:
				return false, nil
			}
		}
		var status struct{ State string }
		if err := m.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(folder.ID), nil, &status); err != nil {
			return false, err
		}
		if status.State != "idle" {
			return false, nil
		}
		for _, member := range folder.Members {
			if member.DeviceID == m.device || !connections.Connections[member.DeviceID].Connected {
				continue
			}
			query := url.Values{"folder": {folder.ID}, "device": {member.DeviceID}}
			var progress struct {
				RemoteState string
				NeedItems   *int64
				NeedDeletes *int64
			}
			if err := m.rest(ctx, "GET", "db/completion?"+query.Encode(), nil, &progress); err != nil {
				return false, err
			}
			switch progress.RemoteState {
			case "paused", "notSharing":
			case "valid":
				if progress.NeedItems == nil || *progress.NeedItems != 0 || progress.NeedDeletes == nil || *progress.NeedDeletes != 0 {
					return false, nil
				}
			default:
				return false, nil
			}
		}
	}
	m.stop()
	return true, nil
}
