package syncthing

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestDeviceConnectionsUseIndividualSyncthingStats(t *testing.T) {
	var connection peerConnection
	err := json.Unmarshal([]byte(`{
		"connected": true, "type": "tcp-client", "address": "192.0.2.10:22000",
		"startedAt": "2026-12-03T08:59:59Z", "inBytesTotal": 300, "outBytesTotal": 400,
		"primary": {
			"type": "tcp-client", "address": "192.0.2.10:22000",
			"startedAt": "2026-12-03T09:00:00Z", "inBytesTotal": 100, "outBytesTotal": 150
		},
		"secondary": [{
			"type": "tcp-server", "address": "127.0.0.1:12345",
			"startedAt": "2026-12-03T08:59:59Z", "inBytesTotal": 200, "outBytesTotal": 250
		}]
	}`), &connection)
	if err != nil {
		t.Fatal(err)
	}
	manager := Manager{tailnetPath: func(device, address string) bool {
		return device == "peer" && address == "127.0.0.1:12345"
	}}
	paths, connections := manager.deviceConnections("peer", connection)
	if !slices.Equal(paths, []string{"tcp", "tailnet"}) || len(connections) != 2 {
		t.Fatalf("paths = %v, connections = %+v", paths, connections)
	}
	if connections[0].InBytes != 100 || connections[0].OutBytes != 150 ||
		connections[1].InBytes != 200 || connections[1].OutBytes != 250 ||
		!connection.mainConnection().StartedAt.After(connection.Secondary[0].StartedAt) {
		t.Fatalf("primary and secondary statistics were conflated: %+v", connections)
	}
}
