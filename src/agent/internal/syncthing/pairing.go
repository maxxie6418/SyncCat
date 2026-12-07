package syncthing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const pairingDuration = 10 * time.Minute

var errPairingClosed = errors.New("配对已关闭，请重新允许配对。")

type pendingDevice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ReceivedAt string `json:"receivedAt,omitempty"`
}

func (m *Manager) pairingOpen() bool {
	return time.Now().Before(m.pairingUntil)
}

func (m *Manager) pendingDevices(ctx context.Context) ([]pendingDevice, error) {
	var observed map[string]struct {
		Name string
		Time time.Time
	}
	if err := m.rest(ctx, "GET", "cluster/pending/devices", nil, &observed); err != nil {
		return nil, err
	}
	openedAt := m.pairingUntil.Add(-pairingDuration)
	out := make([]pendingDevice, 0, len(observed))
	for id, device := range observed {
		// Syncthing records whole seconds. Exclude timestamps that may precede opening.
		if !device.Time.Before(openedAt) && device.Time.Before(m.pairingUntil) {
			out = append(out, pendingDevice{ID: id, Name: device.Name, ReceivedAt: device.Time.UTC().Format(time.RFC3339Nano)})
		}
	}
	slices.SortFunc(out, func(a, b pendingDevice) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *Manager) confirmDevice(ctx context.Context, req Request, id string) error {
	if !m.pairingOpen() {
		return errPairingClosed
	}
	ctx, cancel := context.WithDeadline(ctx, m.pairingUntil)
	defer cancel()
	pending, err := m.pendingDevices(ctx)
	if !m.pairingOpen() {
		return errPairingClosed
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(pending, func(device pendingDevice) bool { return device.ID == id }) {
		return errors.New("本轮未收到该设备的配对请求，请让对方重新连接。")
	}
	req.Action = "add_device"
	err = m.changeDevice(ctx, req, id)
	if err != nil && !m.pairingOpen() {
		return errPairingClosed
	}
	return err
}
