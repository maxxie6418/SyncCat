package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"tailscale.com/atomicfile"
)

// The manager gate serializes all reads and writes. Aliases belong only to
// this node. Never put them in an engine device configuration or a Hello.
type deviceNames struct {
	Owner    string                 `json:"owner"`
	Hostname string                 `json:"hostname,omitempty"`
	Aliases  map[string]deviceAlias `json:"aliases"`
}

type deviceAlias struct {
	Name   string `json:"name"`
	Legacy bool   `json:"legacy,omitempty"`
}

var errDeviceNames = errors.New("设备备注暂不可用，请检查应用数据目录后重启同步引擎。")

func (m *Manager) namesPath() string { return filepath.Join(m.root, "device-names.json") }

func (m *Manager) saveNames(next deviceNames) error {
	data, err := json.Marshal(next)
	if err != nil || atomicfile.WriteFile(m.namesPath(), data, 0600) != nil {
		return errDeviceNames
	}
	m.names = next
	return nil
}

func (m *Manager) prepareDeviceNames(ctx context.Context, follow bool) error {
	var names deviceNames
	raw, err := os.ReadFile(m.namesPath())
	if errors.Is(err, os.ErrNotExist) {
		names = deviceNames{Owner: m.device, Aliases: make(map[string]deviceAlias)}
	} else if err != nil || json.Unmarshal(raw, &names) != nil || names.Owner != m.device || names.Aliases == nil {
		return errDeviceNames
	}
	m.names = names
	configs, err := m.devices(ctx)
	if err != nil {
		return errDeviceNames
	}
	var local deviceConfig
	for _, cfg := range configs {
		if cfg.ID == m.device {
			local = cfg
			break
		}
	}
	if local.ID == "" {
		return errDeviceNames
	}
	if local.Name == "" || local.Name == names.Hostname {
		if err := m.setLocalName(ctx, local, ""); err != nil {
			return errDeviceNames
		}
	}
	if follow {
		return nil
	}

	// Old versions stored user labels and handshake names in the same field.
	// Back up every old name before clearing any of them. A partial migration
	// can resume while the engine's overwrite option is still disabled.
	next := m.names
	next.Aliases = maps.Clone(next.Aliases)
	for _, cfg := range configs {
		if cfg.ID != m.device && cfg.Name != "" && next.Aliases[cfg.ID].Name == "" {
			next.Aliases[cfg.ID] = deviceAlias{Name: cfg.Name, Legacy: true}
		}
	}
	if !maps.Equal(next.Aliases, m.names.Aliases) {
		if err := m.saveNames(next); err != nil {
			return err
		}
	}
	for _, cfg := range configs {
		if cfg.ID != m.device && cfg.Name != "" && cfg.Name == m.names.Aliases[cfg.ID].Name {
			if err := m.patchName(ctx, cfg, ""); err != nil {
				return errDeviceNames
			}
		}
	}
	if m.rest(ctx, "PATCH", "config/options", map[string]bool{"overwriteRemoteDeviceNamesOnConnect": true}, nil) != nil {
		return errDeviceNames
	}
	return nil
}

// Only the first real report resolves a legacy name. If different, keep that
// old name as an explicit alias even when a later report happens to match.
func (m *Manager) resolveLegacyNames(devices []deviceConfig) error {
	var changed map[string]deviceAlias
	for _, cfg := range devices {
		alias := m.names.Aliases[cfg.ID]
		if !alias.Legacy || reportedName(cfg.Name) == "" {
			continue
		}
		if changed == nil {
			changed = maps.Clone(m.names.Aliases)
		}
		if alias.Name == cfg.Name {
			delete(changed, cfg.ID)
		} else {
			changed[cfg.ID] = deviceAlias{Name: alias.Name}
		}
	}
	if changed == nil {
		return nil
	}
	next := m.names
	next.Aliases = changed
	return m.saveNames(next)
}

func (m *Manager) setAlias(id, name string) error {
	if m.namesErr != nil || m.names.Aliases == nil {
		return errDeviceNames
	}
	if m.names.Aliases[id] == (deviceAlias{Name: name}) {
		return nil
	}
	next := m.names
	next.Aliases = maps.Clone(next.Aliases)
	if name == "" {
		delete(next.Aliases, id)
	} else {
		next.Aliases[id] = deviceAlias{Name: name}
	}
	return m.saveNames(next)
}

// Successful removal must still reach the caller's routing cleanup. The
// snapshot surfaces a failed local write, and registration always reconciles
// the alias before allowing this ID back into the engine.
func (m *Manager) forgetAlias(id string) {
	if err := m.setAlias(id, ""); err != nil {
		m.namesErr = err
	}
}

func (m *Manager) setLocalName(ctx context.Context, local deviceConfig, name string) error {
	next := m.names
	next.Hostname = ""
	if name == "" {
		host, err := os.Hostname()
		if err != nil || reportedName(host) == "" {
			return errors.New("无法读取有效的系统主机名。")
		}
		name, next.Hostname = host, host
	}
	if next.Hostname != m.names.Hostname {
		if err := m.saveNames(next); err != nil {
			return err
		}
	}
	return m.patchName(ctx, local, name)
}

func (m *Manager) patchName(ctx context.Context, cfg deviceConfig, name string) error {
	if cfg.Name == name {
		return nil
	}
	return m.rest(ctx, "PATCH", "config/devices/"+url.PathEscape(cfg.ID), map[string]string{"name": name}, nil)
}

func reportedName(raw string) string {
	if !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return ""
	}
	name, _ := validDeviceName(raw)
	return name
}

func (m *Manager) displayDevice(cfg deviceConfig) Device {
	device := Device{ID: cfg.ID, Paused: cfg.Paused, Alias: m.names.Aliases[cfg.ID].Name, Name: reportedName(cfg.Name)}
	if m.namesErr == nil {
		device.ReportedName = device.Name
	}
	if device.Alias != "" {
		device.Name = device.Alias
	}
	return device
}

// IdentityProfile reads both sides of the pairing from the same engine
// configuration, without scanning folders or inferring trust from a route.
func (m *Manager) IdentityProfile(ctx context.Context) (string, []Device, error) {
	if err := m.Health(ctx); err != nil {
		return "", nil, err
	}
	configs, err := m.devices(ctx)
	if err != nil {
		return "", nil, err
	}
	var name string
	devices := make([]Device, 0, len(configs))
	for _, cfg := range configs {
		if cfg.ID == m.device {
			if cfg.Name == "" {
				cfg.Name, _ = os.Hostname()
			}
			name = reportedName(cfg.Name)
			continue
		}
		devices = append(devices, m.displayDevice(cfg))
	}
	if name == "" {
		return "", nil, errors.New("本机设备名称无效。")
	}
	return name, devices, nil
}

func (m *Manager) PairedDevices(ctx context.Context) ([]Device, error) {
	_, peers, err := m.IdentityProfile(ctx)
	return peers, err
}

// LocalName returns only this node's own identity for an authenticated peer.
func (m *Manager) LocalName(ctx context.Context) (string, error) {
	name, _, err := m.IdentityProfile(ctx)
	return name, err
}

// ApplyReportedName is called under the manager gate only after authenticating
// the reporting device. Recheck pairing and pause here before writing.
func (m *Manager) ApplyReportedName(ctx context.Context, deviceID, name string) error {
	id, err := m.peerID(deviceID)
	if err != nil {
		return err
	}
	name = reportedName(name)
	if name == "" {
		return errors.New("对端上报的设备名称无效。")
	}
	if err := m.Health(ctx); err != nil {
		return err
	}
	cfg, err := m.deviceConfig(ctx, id)
	if err != nil {
		return err
	}
	if m.namesErr != nil {
		return m.namesErr
	}
	if cfg.Paused {
		return errors.New("设备已暂停。")
	}
	if err := m.patchName(ctx, cfg, name); err != nil {
		return err
	}
	cfg.Name = name
	return m.resolveLegacyNames([]deviceConfig{cfg})
}
