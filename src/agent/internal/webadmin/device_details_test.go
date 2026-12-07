package webadmin

import (
	"context"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func TestDeviceDetailsKeepLatestConnectionAndLastKnownVersion(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	activity, err := OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	updated := first.Add(time.Hour)
	latest := first.Add(2 * time.Hour)
	tx, err := activity.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, event := range []syncthing.DeviceConnectionEvent{
		{Device: "peer", At: first, EngineVersion: "v2.1.6"},
		{Device: "peer", At: updated, EngineVersion: "v2.1.7"},
		{Device: "peer", At: latest},
		{Device: "peer", At: first, EngineVersion: "v2.1.5"},
	} {
		if err := saveDeviceConnection(ctx, tx, event); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := activity.Close(); err != nil {
		t.Fatal(err)
	}

	activity, err = OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	defer activity.Close()
	devices := []syncthing.Device{{ID: "peer"}, {ID: "unseen"}}
	activity.FillDeviceDetails(ctx, devices)
	peer := devices[0]
	if peer.LastConnectedAt == nil || !peer.LastConnectedAt.Equal(latest) ||
		peer.EngineVersion != "v2.1.7" || peer.EngineVersionAt == nil || !peer.EngineVersionAt.Equal(updated) {
		t.Fatalf("unexpected cached peer details: %+v", peer)
	}
	if devices[1].LastConnectedAt != nil || devices[1].EngineVersion != "" || devices[1].EngineVersionAt != nil {
		t.Fatal("assigned cached metadata to an unobserved device")
	}
}
