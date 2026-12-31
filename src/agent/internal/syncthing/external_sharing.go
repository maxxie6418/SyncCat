package syncthing

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

// All methods below are called under the same manager gate as ordinary
// space edits. No credential is inferred from a device name or IP address.
func (m *Manager) ShareDirectoryVersion(ctx context.Context, space, name string) string {
	if m.Health(ctx) != nil {
		return ""
	}
	var data struct{ Local indexedFile }
	q := url.Values{"folder": {space}, "file": {name}}
	if m.rest(ctx, "GET", "db/file?"+q.Encode(), nil, &data) != nil {
		return ""
	}
	return indexedDirectoryVersion(data.Local)
}

func indexedDirectoryVersion(f indexedFile) string {
	if f.Type != "FILE_INFO_TYPE_DIRECTORY" || f.Deleted || f.Invalid || f.Ignored || f.MustRescan || len(f.Version) == 0 {
		return ""
	}
	version := slices.Clone(f.Version)
	for _, part := range version {
		if part == "" || strings.ContainsRune(part, 0) {
			return ""
		}
	}
	slices.Sort(version)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(version, "\x00"))))
}

func (m *Manager) SharingMember(ctx context.Context, space, device string) bool {
	if m.Health(ctx) != nil || device == "" || device == m.device {
		return false
	}
	folder, e := m.find(ctx, space)
	if e != nil || !plainSharingMember(folder, device) {
		return false
	}
	cfg, e := m.deviceConfig(ctx, device)
	return e == nil && !cfg.Paused && cfg.ID == device
}

func plainSharingMember(folder Space, device string) bool {
	return device != "" && supportedMode(folder.Mode) && !folder.Paused && folder.MarkerName != pendingMarker &&
		slices.ContainsFunc(folder.Members, func(member folderMember) bool { return member.DeviceID == device && !member.Encrypted })
}

type SharingSpace struct {
	ID    string
	Root  string
	Peers []string
}

// The AI working tree lives inside the application's existing local-only
// marker. Syncthing reserves the marker, and SyncCat also protects its ignore
// rule. Do not create a marker in an unowned/legacy space or auto-migrate it.
func (m *Manager) SharingSpaces(ctx context.Context) ([]SharingSpace, error) {
	if m.Health(ctx) != nil {
		return nil, errUnavailable
	}
	folders, e := m.spaces(ctx, false)
	if e != nil {
		return nil, e
	}
	devices, e := m.devices(ctx)
	if e != nil {
		return nil, e
	}
	allowed := map[string]bool{}
	for _, d := range devices {
		if !d.Paused && d.ID != m.device {
			allowed[d.ID] = true
		}
	}
	var result []SharingSpace
	for _, sp := range folders {
		if sp.Paused || !supportedMode(sp.Mode) || sp.MarkerName == pendingMarker {
			continue
		}
		view := SharingSpace{ID: sp.ID}
		for _, member := range sp.Members {
			if allowed[member.DeviceID] && !member.Encrypted && member.DeviceID != "" {
				view.Peers = append(view.Peers, member.DeviceID)
			}
		}
		if len(view.Peers) == 0 {
			continue
		}
		if sp.MarkerName == spaceMarker {
			if root, e := m.allowedDir(sp.Path); e == nil {
				marker := filepath.Join(root, spaceMarker)
				if ok, e := ownedMarker(marker, m.markerSignature()); e == nil && ok {
					// Do not put new work under a manually overridden .stignore.
					if rules, e := m.spaceIgnores(ctx, sp, nil, nil); e == nil && slices.Equal(rules, markerRules(rules)) {
						view.Root = marker
					}
				}
			}
		}
		result = append(result, view)
	}
	return result, nil
}

// Only use a private address observed on a direct Syncthing connection.
// No URL, host supplied by a browser, relay or loopback bridge is dialed.
func (m *Manager) SharingLAN(ctx context.Context, device string) netip.Addr {
	snap, e := m.connections(ctx)
	if e != nil {
		return netip.Addr{}
	}
	return m.sharingEndpoint(device, snap.Connections[device])
}

func (m *Manager) sharingEndpoint(device string, c peerConnection) netip.Addr {
	if !c.Connected || c.Paused {
		return netip.Addr{}
	}
	p := c.mainConnection()
	protocol := m.devicePath(device, p.Address, p.Type)
	if protocol != "tcp" && protocol != "quic" {
		return netip.Addr{}
	}
	host, _, e := net.SplitHostPort(p.Address)
	if e != nil {
		return netip.Addr{}
	}
	ip, e := netip.ParseAddr(host)
	if e != nil || !ip.Unmap().Is4() || !ip.Unmap().IsPrivate() || ip.Zone() != "" {
		return netip.Addr{}
	}
	return ip.Unmap()
}
