package syncthing

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

const publicRelayPool = "dynamic+https://relays.syncthing.net/endpoint"

type peerConnection struct {
	Connected bool      `json:"connected"`
	Address   string    `json:"address"`
	Type      string    `json:"type"`
	StartedAt time.Time `json:"startedAt"`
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
	if !m.nativeSync || m.networkPrepared {
		return nil
	}
	var options struct {
		ListenAddresses       []string
		LocalAnnounceEnabled  bool
		GlobalAnnounceEnabled bool
		RelaysEnabled         bool
		NATEnabled            bool
	}
	if err := m.rest(ctx, "GET", "config/options", nil, &options); err != nil {
		return err
	}
	// Only migrate the exact listening and discovery defaults used by M0.
	if len(options.ListenAddresses) == 1 && options.ListenAddresses[0] == "tcp://127.0.0.1:0" &&
		!options.LocalAnnounceEnabled && !options.GlobalAnnounceEnabled && !options.RelaysEnabled && !options.NATEnabled {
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
