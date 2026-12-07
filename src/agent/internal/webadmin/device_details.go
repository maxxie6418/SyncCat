package webadmin

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"synccat/agent/internal/syncthing"
)

func saveDeviceConnection(ctx context.Context, tx *sql.Tx, connection syncthing.DeviceConnectionEvent) error {
	at := connection.At.UnixMilli()
	var versionAt int64
	if connection.EngineVersion != "" {
		versionAt = at
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO device_details(device, connected_at, engine_version, version_at)
 VALUES(?, ?, ?, ?)
 ON CONFLICT(device) DO UPDATE SET
   connected_at = MAX(device_details.connected_at, excluded.connected_at),
   engine_version = CASE WHEN excluded.version_at > device_details.version_at THEN excluded.engine_version ELSE device_details.engine_version END,
   version_at = MAX(device_details.version_at, excluded.version_at)
 WHERE excluded.connected_at > device_details.connected_at OR excluded.version_at > device_details.version_at`,
		connection.Device, at, connection.EngineVersion, versionAt)
	return err
}

// FillDeviceDetails attaches locally observed metadata to configured devices.
func (a *Activity) FillDeviceDetails(ctx context.Context, devices []syncthing.Device) {
	if a == nil || len(devices) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	byID := make(map[string]*syncthing.Device, len(devices))
	args := make([]any, 0, len(devices))
	for i := range devices {
		device := &devices[i]
		byID[device.ID] = device
		args = append(args, device.ID)
	}
	placeholders := strings.Repeat("?,", len(args)-1) + "?"
	rows, err := a.db.QueryContext(ctx, `SELECT device, connected_at, engine_version, version_at
 FROM device_details WHERE device IN (`+placeholders+`)`, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, version string
		var connectedAt, versionAt int64
		if rows.Scan(&id, &connectedAt, &version, &versionAt) != nil {
			return
		}
		device := byID[id]
		connected := time.UnixMilli(connectedAt).UTC()
		device.LastConnectedAt = &connected
		if versionAt != 0 {
			observed := time.UnixMilli(versionAt).UTC()
			device.EngineVersion = version
			device.EngineVersionAt = &observed
		}
	}
}
