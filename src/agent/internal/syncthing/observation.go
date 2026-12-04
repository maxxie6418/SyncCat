package syncthing

import (
	"context"
	"strconv"
	"time"

	"synccat/agent/internal/observe"
)

// CaptureObservation is called on the agent request loop. The worker only
// accesses the copied API credentials and engine identity for this generation.
func (m *Manager) CaptureObservation() observe.Source {
	if m.cmd == nil || m.client == nil {
		return observe.Source{}
	}
	select {
	case <-m.done:
		return observe.Source{}
	default:
	}
	api, started, verified := m.engineAPI, m.started, m.verified
	device, expected, done, bridge := m.device, m.expected, m.done, m.tailnetPath
	return observe.Source{EnginePID: m.cmd.Process.Pid, Events: api.observationEvents, Read: func(ctx context.Context) (observe.Reading, error) {
		if !verified {
			var status struct{ MyID string }
			var version struct{ Version string }
			if api.rest(ctx, "GET", "system/status", nil, &status) != nil || status.MyID != device ||
				api.rest(ctx, "GET", "system/version", nil, &version) != nil || version.Version != expected {
				return observe.Reading{}, errUnavailable
			}
		}
		current, err := api.connections(ctx)
		if err != nil || current.Connections == nil {
			return observe.Reading{}, errUnavailable
		}
		select {
		case <-done:
			return observe.Reading{}, errUnavailable
		default:
		}
		reading := observe.Reading{Engine: started, Totals: make(map[string]observe.Counters, len(current.Connections))}
		for peer, connection := range current.Connections {
			if peer == device {
				continue
			}
			reading.Totals[peer] = observe.Counters{In: connection.InBytes, Out: connection.OutBytes}
			if connection.Connected {
				reading.Links = append(reading.Links, observationLinks(peer, connection, bridge)...)
			}
		}
		return reading, nil
	}}
}

func (api engineAPI) observationEvents(ctx context.Context, since int) ([]observe.EngineEvent, error) {
	var items []struct {
		ID   int
		Type string
		Time time.Time
		Data struct{ ID, Device string }
	}
	if err := api.rest(ctx, "GET", "events?events=DeviceConnected,DeviceDisconnected&timeout=1&since="+strconv.Itoa(since), nil, &items); err != nil {
		return nil, err
	}
	result := make([]observe.EngineEvent, 0, len(items))
	for _, item := range items {
		device := item.Data.ID
		if device == "" {
			device = item.Data.Device
		}
		result = append(result, observe.EngineEvent{ID: item.ID, At: item.Time, Device: device, Opened: item.Type == "DeviceConnected"})
	}
	return result, nil
}

func observationLinks(device string, peer peerConnection, bridge func(string, string) bool) []observe.Link {
	if peer.Primary == nil || peer.Primary.Address == "" || peer.Primary.StartedAt.IsZero() {
		return []observe.Link{{Device: device, Key: "aggregate", Channel: "unknown", Path: "unknown"}}
	}
	links := make([]observe.Link, 0, 1+len(peer.Secondary))
	appendLink := func(connection connectionInfo) {
		path, channel := connectionPath(connection.Type), "native"
		if path == "tcp" && bridge != nil && bridge(device, connection.Address) {
			channel, path = "tailnet", "unknown"
		} else if path == "" {
			channel, path = "unknown", "unknown"
		}
		key := connection.Address + "\x00" + connection.Type + "\x00" + connection.StartedAt.UTC().Format(time.RFC3339Nano)
		links = append(links, observe.Link{Device: device, Key: key, Channel: channel, Path: path, In: connection.InBytes, Out: connection.OutBytes})
	}
	appendLink(*peer.Primary)
	for _, secondary := range peer.Secondary {
		if secondary.Address == "" || secondary.StartedAt.IsZero() {
			return []observe.Link{{Device: device, Key: "aggregate", Channel: "unknown", Path: "unknown"}}
		}
		appendLink(secondary)
	}
	return links
}
