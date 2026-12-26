package syncthing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only these two named options can be edited. Neither listener ports nor
// local discovery, NAT, peer addresses or Tailnet routes are writable here.
type NetworkRequest struct {
	Service  string   `json:"service"`
	Revision string   `json:"revision"`
	Mode     string   `json:"mode"`
	Servers  []string `json:"servers"`
}

type networkOptions struct {
	GlobalAnnounceEnabled, LocalAnnounceEnabled, RelaysEnabled bool
	GlobalAnnounceServers, ListenAddresses                     []string
}
type networkHistory struct {
	After  string
	Before networkOptions
}
type networkSetting struct {
	Mode     string   `json:"mode"`
	Servers  []string `json:"servers"`
	Revision string   `json:"revision"`
	ReadOnly bool     `json:"readOnly,omitempty"`
	CanUndo  bool     `json:"canUndo,omitempty"`
	Healthy  int      `json:"healthy"`
	Failed   int      `json:"failed"`
}
type networkSettings struct {
	Discovery networkSetting `json:"discovery"`
	Relay     networkSetting `json:"relay"`
	Local     bool           `json:"local"`
	Checked   int64          `json:"checked"`
}

func pristineNetwork(list []string, local, global, relay, nat bool) bool {
	return len(list) == 1 && list[0] == "tcp://127.0.0.1:0" && !local && !global && !relay && !nat
}
func isRelayListener(addr string) bool {
	return strings.HasPrefix(addr, "relay://") || strings.HasPrefix(addr, "dynamic+https://") || strings.HasPrefix(addr, "dynamic+http://")
}
func (o networkOptions) patch(service string) map[string]any {
	if service == "relay" {
		return map[string]any{"listenAddresses": o.ListenAddresses, "relaysEnabled": o.RelaysEnabled}
	}
	return map[string]any{"globalAnnounceServers": o.GlobalAnnounceServers, "globalAnnounceEnabled": o.GlobalAnnounceEnabled}
}
func (o networkOptions) revision(service string) string {
	b, _ := json.Marshal(o.patch(service))
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var errNetworkAddress = errors.New("请检查地址格式。发现服务使用 HTTPS，中继使用 relay://主机:端口/?id=设备ID。不能包含账号、密码或令牌。")
var errNetworkUnknown = errors.New("存在不支持的现有地址，已保留原配置。")

func validServer(service, addr string) bool {
	if len(addr) == 0 || len(addr) > 400 || strings.ContainsAny(addr, "#%\\ \r\n\t") {
		return false
	}
	u, e := url.Parse(addr)
	if e != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.ForceQuery {
		return false
	}
	if u.Port() != "" {
		if p, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || p == 0 {
			return false
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		ip = ip.Unmap()
		if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			return false
		}
	} else {
		name := strings.ToLower(u.Hostname())
		if len(name) > 253 || !strings.Contains(name, ".") || strings.HasSuffix(name, ".localhost") {
			return false
		}
		for _, part := range strings.Split(name, ".") {
			if part == "" || len(part) > 63 || strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
				return false
			}
			for _, c := range part {
				if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
					return false
				}
			}
		}
	}
	if service == "relay" {
		if !strings.HasPrefix(addr, "relay://") || u.Port() == "" || u.Path != "" && u.Path != "/" || u.RawQuery == "" {
			return false
		}
	} else if !strings.HasPrefix(addr, "https://") || u.Path != "" && u.Path != "/" && u.Path != "/v2/" {
		return false
	}
	if u.RawQuery != "" {
		id, err := normalizeDeviceID(u.Query().Get("id"))
		if err != nil || u.RawQuery != "id="+id {
			return false
		}
	}
	return true
}
func (o networkOptions) describe(service string, undo networkHistory) networkSetting {
	v := networkSetting{Revision: o.revision(service), Servers: []string{}}
	enabled, list, public := o.GlobalAnnounceEnabled, o.GlobalAnnounceServers, "default"
	if service == "relay" {
		enabled, list, public = o.RelaysEnabled, o.ListenAddresses, publicRelayPool
	}
	hasPublic := false
	for _, s := range list {
		if s == public {
			hasPublic = true
			continue
		}
		if service == "relay" && !isRelayListener(s) {
			if s == "default" {
				v.ReadOnly = true
			}
			continue
		}
		// Never echo raw URLs containing credentials, tokens or unrecognised settings.
		if !validServer(service, s) {
			v.ReadOnly = true
			continue
		}
		v.Servers = append(v.Servers, s)
	}
	v.CanUndo = undo.After == v.Revision
	switch {
	case !enabled:
		v.Mode = "off"
	case hasPublic && len(v.Servers) > 0:
		v.Mode = "mixed"
	case hasPublic:
		v.Mode = "public"
	case len(v.Servers) > 0:
		v.Mode = "private"
	default:
		v.Mode = "unknown"
		v.ReadOnly = true
	}
	if v.ReadOnly {
		v.Mode = "unknown"
	}
	return v
}
func (o networkOptions) update(q NetworkRequest, h networkHistory) (networkOptions, error) {
	v := o.describe(q.Service, h)
	if q.Revision != v.Revision {
		return o, errPolicyChanged
	}
	if v.ReadOnly {
		return o, errNetworkUnknown
	}
	if q.Mode == "undo" {
		if !v.CanUndo {
			return o, errPolicyChanged
		}
		return h.Before, nil
	}
	if !slices.Contains([]string{"public", "private", "mixed", "off"}, q.Mode) {
		return o, errNative
	}
	custom := q.Mode == "private" || q.Mode == "mixed"
	if len(q.Servers) > 8 || custom != (len(q.Servers) > 0) {
		return o, errors.New("自建服务请填写 1 至 8 个地址。")
	}
	for i, s := range q.Servers {
		if !validServer(q.Service, s) || slices.Contains(q.Servers[:i], s) {
			return o, errNetworkAddress
		}
	}
	next := o
	// Disable without discarding a known list. Never rebuild the public pool
	// for a private listener on failure, during restart, or on status refresh.
	if q.Service == "relay" {
		next.RelaysEnabled = q.Mode != "off"
		if next.RelaysEnabled {
			list := slices.DeleteFunc(slices.Clone(o.ListenAddresses), isRelayListener)
			if len(list) == 0 {
				return o, errNetworkUnknown
			}
			if q.Mode != "private" {
				list = append(list, publicRelayPool)
			}
			next.ListenAddresses = append(list, q.Servers...)
		}
	} else {
		next.GlobalAnnounceEnabled = q.Mode != "off"
		if next.GlobalAnnounceEnabled {
			list := []string{}
			if q.Mode != "private" {
				list = append(list, "default")
			}
			next.GlobalAnnounceServers = append(list, q.Servers...)
		}
	}
	return next, nil
}

// Syncthing 2.1.7 expands "default" into three discovery URLs. Its
// discovery client removes the query string before reporting global@URL.
// During reconfiguration old entries may remain in /system/status briefly.
func (o networkOptions) currentDiscovery(key string) bool {
	addr, ok := strings.CutPrefix(key, "global@")
	if !ok || !o.GlobalAnnounceEnabled || !strings.HasPrefix(addr, "https://") {
		return false
	}
	for _, server := range o.GlobalAnnounceServers {
		if server == "default" {
			switch addr {
			case "https://discovery-announce-v4.syncthing.net/v2/",
				"https://discovery-announce-v6.syncthing.net/v2/",
				"https://discovery-lookup.syncthing.net/v2/":
				return true
			}
		} else if base, _, _ := strings.Cut(server, "?"); base == addr {
			return true
		}
	}
	return false
}

func (m *Manager) discoveryRelay(ctx context.Context, q *NetworkRequest) (networkSettings, error) {
	const endpoint = "config/options"
	var o networkOptions
	var result networkSettings
	if err := m.rest(ctx, "GET", endpoint, nil, &o); err != nil {
		return result, err
	}
	if q != nil {
		if q.Service != "relay" && q.Service != "discovery" {
			return result, errNative
		}
		next, err := o.update(*q, m.networkUndo[q.Service])
		if err != nil {
			return result, err
		}
		if next.revision(q.Service) != q.Revision {
			if err = m.rest(ctx, "PATCH", endpoint, next.patch(q.Service), nil); err != nil {
				return result, err
			}
			var applied networkOptions
			if m.rest(ctx, "GET", endpoint, nil, &applied) != nil || applied.revision(q.Service) != next.revision(q.Service) {
				restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer cancel()
				var check networkOptions
				if m.rest(restore, "PATCH", endpoint, o.patch(q.Service), nil) != nil || m.rest(restore, "GET", endpoint, nil, &check) != nil || check.revision(q.Service) != q.Revision {
					return result, errors.New("无法确认配置已恢复，请重新读取并核对。")
				}
				return result, errors.New("引擎回读不一致，已恢复原配置。")
			}
			if m.networkUndo == nil {
				m.networkUndo = make(map[string]networkHistory)
			}
			m.networkUndo[q.Service] = networkHistory{Before: o, After: applied.revision(q.Service)}
			if m.inviteNetworkChanged != nil {
				close(m.inviteNetworkChanged)
				m.inviteNetworkChanged = nil
			}
			o = applied
		}
	}
	result.Discovery = o.describe("discovery", m.networkUndo["discovery"])
	result.Relay = o.describe("relay", m.networkUndo["relay"])
	result.Local = o.LocalAnnounceEnabled
	// Use the engine's actual listener and registration checks. No unverified
	// browser-supplied target can turn a status query into a network probe.
	var status struct {
		DiscoveryStatus         map[string]struct{ Error *string }
		ConnectionServiceStatus map[string]dataListener
	}
	if m.rest(ctx, "GET", "system/status", nil, &status) == nil {
		result.Checked = time.Now().UnixMilli()
		for k, v := range status.DiscoveryStatus {
			if !o.currentDiscovery(k) {
				continue
			}
			if v.Error != nil && *v.Error != "" {
				result.Discovery.Failed++
			} else {
				result.Discovery.Healthy++
			}
		}
		for k, v := range status.ConnectionServiceStatus {
			if !o.RelaysEnabled || !isRelayListener(k) || !slices.Contains(o.ListenAddresses, k) {
				continue
			}
			if v.Error != nil && *v.Error != "" {
				result.Relay.Failed++
			} else if len(v.LANAddresses) > 0 {
				result.Relay.Healthy++
			}
		}
	}
	return result, nil
}
