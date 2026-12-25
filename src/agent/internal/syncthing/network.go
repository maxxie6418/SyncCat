package syncthing

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const publicRelayPool = "dynamic+https://relays.syncthing.net/endpoint"

func (m *Manager) BridgeTargets(ctx context.Context) (string, []string, error) {
	if state, _ := m.status(ctx); state != "ready" {
		return "", nil, errUnavailable
	}
	if err := m.prepareNetwork(ctx); err != nil {
		return "", nil, err
	}
	var current struct {
		ConnectionServiceStatus map[string]struct {
			Error string   `json:"error"`
			LAN   []string `json:"lanAddresses"`
		} `json:"connectionServiceStatus"`
	}
	if err := m.rest(ctx, "GET", "system/status", nil, &current); err != nil {
		return "", nil, err
	}
	_, managementPort, _ := net.SplitHostPort(m.address)
	var endpoints []string
	for _, service := range current.ConnectionServiceStatus {
		if service.Error != "" {
			continue
		}
		for _, address := range service.LAN {
			endpoint, err := url.Parse(address)
			if err != nil || endpoint.Scheme != "tcp" {
				continue
			}
			port, err := strconv.ParseUint(endpoint.Port(), 10, 16)
			if err != nil || port == 0 || endpoint.Port() == managementPort {
				continue
			}
			switch endpoint.Hostname() {
			case "", "0.0.0.0", "127.0.0.1":
				endpoints = append(endpoints, net.JoinHostPort("127.0.0.1", endpoint.Port()))
			case "::", "::1":
				endpoints = append(endpoints, net.JoinHostPort("::1", endpoint.Port()))
			}
		}
	}
	if len(endpoints) == 0 {
		return "", nil, errors.New("受管引擎的本机 TCP 同步端口尚未就绪。")
	}
	sort.Strings(endpoints)
	devices, err := m.devices(ctx)
	if err != nil {
		return "", nil, err
	}
	peers := make([]string, 0, len(devices))
	for _, device := range devices {
		if device.ID != m.device {
			peers = append(peers, device.ID)
		}
	}
	return endpoints[0], peers, nil
}

type connectionInfo struct {
	Address   string    `json:"address"`
	Type      string    `json:"type"`
	StartedAt time.Time `json:"startedAt"`
	InBytes   int64     `json:"inBytesTotal"`
	OutBytes  int64     `json:"outBytesTotal"`
}

type peerConnection struct {
	connectionInfo
	Paused        bool             `json:"paused"`
	ClientVersion string           `json:"clientVersion"`
	Connected     bool             `json:"connected"`
	Primary       *connectionInfo  `json:"primary"`
	Secondary     []connectionInfo `json:"secondary"`
}

func (connection peerConnection) mainConnection() connectionInfo {
	if connection.Primary != nil && connection.Primary.Address != "" {
		return *connection.Primary
	}
	return connection.connectionInfo
}

type DeviceConnection struct {
	Path      string    `json:"path,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	InBytes   int64     `json:"inBytesTotal"`
	OutBytes  int64     `json:"outBytesTotal"`
}

func (m *Manager) devicePath(device, address, kind string) string {
	if connectionPath(kind) == "tcp" && m.tailnetPath != nil && m.tailnetPath(device, address) {
		return "tailnet"
	}
	return connectionPath(kind)
}

func (m *Manager) deviceConnections(device string, connection peerConnection) ([]string, []DeviceConnection) {
	var paths []string
	var evidence []DeviceConnection
	appendConnection := func(info connectionInfo, hasIndividualStats bool) {
		path := m.devicePath(device, info.Address, info.Type)
		if path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
		if hasIndividualStats {
			evidence = append(evidence, DeviceConnection{Path: path, StartedAt: info.StartedAt, InBytes: info.InBytes, OutBytes: info.OutBytes})
		}
	}
	appendConnection(connection.mainConnection(), connection.Primary != nil && connection.Primary.Address != "")
	for _, secondary := range connection.Secondary {
		appendConnection(secondary, true)
	}
	return paths, evidence
}

type networkSnapshot struct {
	Total       *TransferTotals           `json:"total"`
	Connections map[string]peerConnection `json:"connections"`
}

// NetworkProvider reads the effective connections, independently of folder policy.
type NetworkProvider interface {
	connections(context.Context) (networkSnapshot, error)
}

func (api engineAPI) connections(ctx context.Context) (networkSnapshot, error) {
	var result networkSnapshot
	err := api.rest(ctx, "GET", "system/connections", nil, &result)
	return result, err
}

func connectionPath(kind string) string {
	protocol, _, _ := strings.Cut(strings.ToLower(kind), "-")
	switch protocol {
	case "tcp", "quic", "relay":
		return protocol
	default:
		return ""
	}
}

// Allocate a port that can be used by both transports, independently of the
// default system Syncthing port. The chosen address is persisted by the engine.
func nativeSyncPort() (string, error) {
	for range 8 {
		tcp, err := net.Listen("tcp", ":0")
		if err != nil {
			return "", err
		}
		port := strconv.Itoa(tcp.Addr().(*net.TCPAddr).Port)
		if port != "22000" {
			udp, udpErr := net.ListenPacket("udp", ":"+port)
			if udpErr == nil {
				_ = udp.Close()
				_ = tcp.Close()
				return port, nil
			}
		}
		_ = tcp.Close()
	}
	return "", errors.New("无法为原生同步分配独立端口。")
}

func (m *Manager) prepareNetwork(ctx context.Context) error {
	if m.networkPrepared {
		return nil
	}
	var options struct {
		LimitBandwidthInLan                 bool
		ListenAddresses                     []string
		LocalAnnounceEnabled                bool
		GlobalAnnounceEnabled               bool
		RelaysEnabled                       bool
		NATEnabled                          bool
		OverwriteRemoteDeviceNamesOnConnect bool
	}
	if err := m.rest(ctx, "GET", "config/options", nil, &options); err != nil {
		return err
	}
	// A failed name migration must not prevent sync, pause or removal.
	m.namesErr = m.prepareDeviceNames(ctx, options.OverwriteRemoteDeviceNamesOnConnect)
	// Syncthing classifies the local Tailnet bridge as LAN. Apply the same
	// scope to existing and new global/device limits. Zero still means unlimited.
	if !options.LimitBandwidthInLan {
		if err := m.rest(ctx, "PATCH", "config/options", map[string]bool{"limitBandwidthInLan": true}, nil); err != nil {
			return err
		}
	}
	if !m.nativeSync {
		m.networkPrepared = true
		return nil
	}
	if m.nativePort != 0 {
		// Docker owns its published direct ports. Discovery and relay choices
		// belong to the engine after the one-time local-only profile migration.
		port := strconv.Itoa(int(m.nativePort))
		addresses := []string{"tcp://:" + port, "quic://:" + port}
		patch := map[string]any{}
		if pristineNetwork(options.ListenAddresses, options.LocalAnnounceEnabled, options.GlobalAnnounceEnabled, options.RelaysEnabled, options.NATEnabled) {
			addresses = append(addresses, publicRelayPool)
			patch["globalAnnounceEnabled"] = true
			patch["relaysEnabled"] = true
		} else {
			for _, address := range options.ListenAddresses {
				if isRelayListener(address) {
					addresses = append(addresses, address)
				}
			}
		}
		if !slices.Equal(options.ListenAddresses, addresses) {
			patch["listenAddresses"] = addresses
		}
		if options.LocalAnnounceEnabled {
			patch["localAnnounceEnabled"] = false
		}
		if options.NATEnabled {
			patch["natEnabled"] = false
		}
		if len(patch) > 0 {
			if err := m.rest(ctx, "PATCH", "config/options", patch, nil); err != nil {
				return err
			}
		}
		m.networkPrepared = true
		return nil
	}
	// Only migrate the exact listening and discovery defaults used by M0.
	if pristineNetwork(options.ListenAddresses, options.LocalAnnounceEnabled, options.GlobalAnnounceEnabled, options.RelaysEnabled, options.NATEnabled) {
		port, err := nativeSyncPort()
		if err != nil {
			return err
		}
		patch := map[string]any{
			"listenAddresses":       []string{"tcp://:" + port, "quic://:" + port, publicRelayPool},
			"localAnnounceEnabled":  true,
			"globalAnnounceEnabled": true,
			"relaysEnabled":         true,
		}
		if err := m.rest(ctx, "PATCH", "config/options", patch, nil); err != nil {
			return err
		}
	}
	m.networkPrepared = true
	return nil
}
