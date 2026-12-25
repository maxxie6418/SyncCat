package syncthing

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

type Device struct {
	DiscoveredAt       int64              `json:"discoveredAt,omitempty"`
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	Alias              string             `json:"alias"`
	ReportedName       string             `json:"reportedName"`
	Paused             bool               `json:"paused"`
	Connected          *bool              `json:"connected,omitempty"`
	TailnetBound       *bool              `json:"tailnetBound,omitempty"`
	TailnetAutoBound   bool               `json:"tailnetAutoBound,omitempty"`
	TailnetAutoBlocked bool               `json:"tailnetAutoBlocked,omitempty"`
	TailnetOnline      *bool              `json:"tailnetOnline,omitempty"`
	TailnetProbe       string             `json:"tailnetProbe,omitempty"`
	Path               string             `json:"path,omitempty"`
	Paths              []string           `json:"paths,omitempty"`
	Address            string             `json:"address,omitempty"`
	Connections        []DeviceConnection `json:"connections,omitempty"`
	SelectedRoute      string             `json:"selectedRoute,omitempty"`
	LastConnectedAt    *time.Time         `json:"lastConnectedAt,omitempty"`
	EngineVersion      string             `json:"engineVersion,omitempty"`
	EngineVersionAt    *time.Time         `json:"engineVersionAt,omitempty"`
}

type deviceConfig struct {
	ID             string          `json:"deviceID"`
	Name           string          `json:"name"`
	Paused         bool            `json:"paused"`
	Addresses      []string        `json:"addresses"`
	IgnoredFolders []ignoredFolder `json:"ignoredFolders"`
}

func (m *Manager) PeerRouting(ctx context.Context, device string) ([]string, bool, error) {
	if state, _ := m.status(ctx); state != "ready" {
		return nil, false, errUnavailable
	}
	id, err := m.peerID(device)
	if err != nil {
		return nil, false, err
	}
	config, err := m.deviceConfig(ctx, id)
	return config.Addresses, config.Paused, err
}

// DeviceID normalizes a peer identity at the application boundary.
func (m *Manager) DeviceID(value string) (string, error) { return m.peerID(value) }

func (m *Manager) WritePeerRouting(ctx context.Context, id string, addresses []string, pause *bool) error {
	patch := make(map[string]any, 2)
	if addresses != nil {
		patch["addresses"] = addresses
	}
	if pause != nil {
		patch["paused"] = *pause
	}
	if err := m.rest(ctx, "PATCH", "config/devices/"+url.PathEscape(id), patch, nil); err != nil {
		return err
	}
	updated, err := m.deviceConfig(ctx, id)
	if err != nil {
		return err
	}
	if addresses != nil && !slices.Equal(addresses, updated.Addresses) || pause != nil && *pause != updated.Paused {
		return errors.New("同步引擎尚未应用设备通道设置。")
	}
	return nil
}

type ignoredFolder struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Time  string `json:"time"`
}

func normalizeDeviceID(value string) (string, error) {
	id := strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, value)
	if len(id) != 56 || strings.IndexFunc(id, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '2' || r > '7')
	}) >= 0 {
		return "", errors.New("请输入完整的 Syncthing Device ID。")
	}
	parts := make([]string, 0, 8)
	for i := 0; i < len(id); i += 7 {
		parts = append(parts, id[i:i+7])
	}
	return strings.Join(parts, "-"), nil
}

func (m *Manager) devices(ctx context.Context) ([]deviceConfig, error) {
	var devices []deviceConfig
	err := m.rest(ctx, "GET", "config/devices", nil, &devices)
	if err == nil && m.networkPrepared && m.namesErr == nil {
		m.namesErr = m.resolveLegacyNames(devices)
	}
	return devices, err
}

func (m *Manager) peerID(value string) (string, error) {
	id, err := normalizeDeviceID(value)
	if err != nil {
		return "", err
	}
	if id == m.device {
		return "", errors.New("请选择本机以外的设备。")
	}
	return id, nil
}

var errDeviceAbsent = errors.New("该设备尚未添加，请先配对。")

func (m *Manager) deviceConfig(ctx context.Context, id string) (deviceConfig, error) {
	devices, err := m.devices(ctx)
	if err != nil {
		return deviceConfig{}, err
	}
	for _, device := range devices {
		if device.ID == id {
			return device, nil
		}
	}
	return deviceConfig{}, errDeviceAbsent
}

func validDeviceName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if len([]rune(name)) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("请输入有效的单行设备名称，最多 80 个字符。")
	}
	return name, nil
}

func (m *Manager) renameDevice(ctx context.Context, req Request) error {
	id, err := normalizeDeviceID(req.DeviceID)
	if err != nil {
		return err
	}
	name, err := validDeviceName(req.Label)
	if err != nil {
		return err
	}
	device, err := m.deviceConfig(ctx, id)
	if err != nil {
		return err
	}
	if m.namesErr != nil {
		return m.namesErr
	}
	if id != m.device {
		return m.setAlias(id, name)
	}
	return m.setLocalName(ctx, device, name)
}

func (m *Manager) changeDevice(ctx context.Context, req Request, id string) error {
	device, err := m.deviceConfig(ctx, id)
	if err != nil && !errors.Is(err, errDeviceAbsent) {
		return err
	}
	if req.Action == "add_device" {
		if err == nil {
			return nil
		}
		name, err := validDeviceName(req.Label)
		if err != nil {
			return err
		}
		var cfg map[string]any
		if err := m.rest(ctx, "GET", "config/defaults/device", nil, &cfg); err != nil {
			return err
		}
		cfg["deviceID"], cfg["name"], cfg["paused"] = id, "", false
		cfg["addresses"], cfg["autoAcceptFolders"], cfg["introducer"] = []string{"dynamic"}, false, false
		cfg["ignoredFolders"] = nil
		if m.beforePeerRegistration != nil {
			if err := m.beforePeerRegistration(id); err != nil {
				return errors.New("无法清理旧设备绑定，请检查 Tailnet 设置后重试配对。")
			}
		}
		// Clear a stale alias from an interrupted removal before registering
		// this ID. Never send a local remark to the engine.
		if err := m.setAlias(id, name); err != nil {
			return err
		}
		return m.rest(ctx, "POST", "config/devices", cfg, nil)
	}
	if req.Action == "remove_device" && errors.Is(err, errDeviceAbsent) {
		m.forgetAlias(id)
		return nil
	}
	if err != nil {
		return err
	}
	endpoint := "config/devices/" + url.PathEscape(device.ID)
	if req.Action == "remove_device" {
		if err := m.rest(ctx, "DELETE", endpoint, nil, nil); err != nil {
			return err
		}
		for key := range m.peerProgress {
			if key.device == device.ID {
				delete(m.peerProgress, key)
			}
		}
		m.forgetAlias(id)
		return nil
	}
	if req.Paused == nil {
		return errors.New("缺少设备暂停状态。")
	}
	return m.rest(ctx, "PATCH", endpoint, map[string]bool{"paused": *req.Paused}, nil)
}

// DiscoveredAddresses returns the size of the engine's discovery cache for
// this peer. It neither exposes addresses nor claims a successful connection.
func (m *Manager) DiscoveredAddresses(ctx context.Context, device string) *int {
	var cache map[string]struct{ Addresses []string }
	if m.rest(ctx, "GET", "system/discovery", nil, &cache) != nil {
		return nil
	}
	n := len(cache[device].Addresses)
	return &n
}

func (m *Manager) PeerDisconnected(ctx context.Context, device string) error {
	snapshot, err := m.connections(ctx)
	peer, ok := snapshot.Connections[device]
	if err != nil || !ok {
		return errors.New("无法核实设备连接，稍后再试。")
	}
	if peer.Paused {
		return errors.New("设备已暂停，请先恢复。")
	}
	if peer.Connected {
		return errors.New("设备已连接，无需重试。")
	}
	return nil
}
