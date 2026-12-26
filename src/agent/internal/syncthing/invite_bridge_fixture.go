//go:build synccat_integration

package syncthing

import (
	"context"
	"net/url"
)

// NewIsolatedInviteBridge is only available in integration tests. There is
// no public discovery, NAT, LAN discovery, or external relay fallback.
func (m *Manager) NewIsolatedInviteBridge(ctx context.Context, relay string) (*InviteBridge, error) {
	addr := relay
	if relay != "" {
		if !bridgeLoopback(relay, "relay") {
			return nil, errBridgeInvalid
		}
	} else {
		value, err := freeAddress()
		if err != nil {
			return nil, err
		}
		addr = "tcp://" + value
	}
	return m.startInviteBridge(ctx, networkOptions{ListenAddresses: []string{addr}, RelaysEnabled: relay != ""}, addr)
}

func (b *InviteBridge) Address() string { return b.isolated }

// NewDiscoveryTestBridge lets the real engine resolve peers dynamically,
// using only the loopback discovery responder provided by the integration test.
func (m *Manager) NewDiscoveryTestBridge(ctx context.Context, relay, discovery string) (*InviteBridge, error) {
	u, err := url.Parse(discovery)
	if err != nil || !bridgeLoopback(relay, "relay") || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.RawQuery != "noannounce&insecure" {
		return nil, errBridgeInvalid
	}
	b, err := m.startInviteBridge(ctx, networkOptions{
		ListenAddresses: []string{relay}, RelaysEnabled: true,
		GlobalAnnounceServers: []string{discovery}, GlobalAnnounceEnabled: true,
	}, relay)
	if err != nil {
		return nil, err
	}
	b.addresses = []string{"dynamic"}
	return b, nil
}
