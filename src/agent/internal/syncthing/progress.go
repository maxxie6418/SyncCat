package syncthing

import (
	"context"
	"net"
	"net/url"
	"sort"
	"sync"
	"time"
)

type folderPeerKey struct {
	folder string
	device string
}

type PeerProgress struct {
	DeviceID    string   `json:"deviceId"`
	State       string   `json:"state"`
	Completion  *float64 `json:"completion,omitempty"`
	NeedItems   *int64   `json:"needItems,omitempty"`
	NeedDeletes *int64   `json:"needDeletes,omitempty"`
	ObservedAt  string   `json:"observedAt,omitempty"`
	Stale       bool     `json:"stale,omitempty"`
}

func (m *Manager) readProgress(ctx context.Context, key folderPeerKey, connection peerConnection) PeerProgress {
	previous, seen := m.peerProgress[key]
	unknown := PeerProgress{DeviceID: key.device, State: "unknown"}
	if seen {
		previous.Stale = true
		unknown = previous
	}
	if !connection.Connected || ctx.Err() != nil {
		return unknown
	}
	query := url.Values{"folder": {key.folder}, "device": {key.device}}
	var remote struct {
		RemoteState string
		Completion  *float64
		NeedItems   *int64
		NeedDeletes *int64
	}
	if err := m.rest(ctx, "GET", "db/completion?"+query.Encode(), nil, &remote); err != nil {
		return unknown
	}
	result := PeerProgress{DeviceID: key.device, State: remote.RemoteState, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	switch remote.RemoteState {
	case "valid":
		result.Completion, result.NeedItems, result.NeedDeletes = remote.Completion, remote.NeedItems, remote.NeedDeletes
	case "paused", "notSharing":
	default:
		return unknown
	}
	return result
}

func (m *Manager) observePeers(ctx context.Context, network NetworkProvider, result *Snapshot) {
	// Optional peer reads share a bounded budget with the existing snapshot.
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	observed, err := network.connections(ctx)
	if err == nil {
		result.Traffic = observed.Total
		if observed.Connections != nil {
			online := 1
			for id, peer := range observed.Connections {
				if id != m.device && peer.Connected {
					online++
				}
			}
			result.OnlineDeviceCount = &online
		}
	}

	devices, err := m.devices(ctx)
	if err == nil {
		result.Devices = make([]Device, 0, len(devices))
		configured := make(map[string]deviceConfig, len(devices))
		for _, cfg := range devices {
			if cfg.ID == m.device {
				if cfg.Name != "" {
					result.DeviceName = cfg.Name
				}
				continue
			}
			configured[cfg.ID] = cfg
			device := m.displayDevice(cfg)
			if observed.Connections != nil {
				connection := observed.Connections[cfg.ID]
				device.Connected = &connection.Connected
				if connection.Connected {
					primary := connection.mainConnection()
					device.Path = m.devicePath(cfg.ID, primary.Address, primary.Type)
					device.Paths, device.Connections = m.deviceConnections(cfg.ID, connection)
					if _, _, err := net.SplitHostPort(primary.Address); err == nil && device.Path != "tailnet" {
						device.Address = primary.Address
					}
				}
			}
			result.Devices = append(result.Devices, device)
		}
		sort.Slice(result.Devices, func(i, j int) bool {
			if result.Devices[i].Name == result.Devices[j].Name {
				return result.Devices[i].ID < result.Devices[j].ID
			}
			return result.Devices[i].Name < result.Devices[j].Name
		})
		if invites, err := m.invitations(ctx); err == nil {
			result.Invitations = invites[:0]
			for _, invite := range invites {
				if device, ok := configured[invite.DeviceID]; ok && !device.rejected(invite.FolderID) {
					result.Invitations = append(result.Invitations, invite)
				}
			}
		}
	}
	m.observeSpaceProgress(ctx, result.Spaces, observed.Connections)
}

func (m *Manager) observeSpaceProgress(ctx context.Context, spaces []Space, connections map[string]peerConnection) {
	if m.peerProgress == nil {
		m.peerProgress = make(map[folderPeerKey]PeerProgress)
	}
	// Workers only read the previous sample. Publish after all reads finish.
	type job struct {
		key    folderPeerKey
		target *PeerProgress
	}
	var jobs []job
	for i := range spaces {
		space := &spaces[i]
		space.checkSources(m.device, connections)
		space.Peers = make([]PeerProgress, 0, len(space.Members))
		for _, member := range space.Members {
			if member.DeviceID == m.device {
				continue
			}
			key := folderPeerKey{folder: space.ID, device: member.DeviceID}
			space.Peers = append(space.Peers, PeerProgress{})
			jobs = append(jobs, job{key, &space.Peers[len(space.Peers)-1]})
		}
	}
	var wg sync.WaitGroup
	work := make(chan job)
	for range min(3, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				*j.target = m.readProgress(ctx, j.key, connections[j.key.device])
			}
		}()
	}
	for _, j := range jobs {
		work <- j
	}
	close(work)
	wg.Wait()
	next := make(map[folderPeerKey]PeerProgress, len(jobs))
	for _, j := range jobs {
		if j.target.State != "unknown" {
			next[j.key] = *j.target
		}
	}
	m.peerProgress = next
}
