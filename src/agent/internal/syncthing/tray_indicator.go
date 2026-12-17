package syncthing

import (
	"context"
	"time"

	"synccat/agent/internal/observe"
)

// WatchTray runs only in the desktop agent. Copy the engine generation under
// the command gate, then sample outside it. Never query file lists or paths.
func WatchTray(ctx context.Context, m *Manager, local func(context.Context, func() error) error, updates chan<- string) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var monitor trayMonitor
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		var api engineAPI
		var source observe.Source
		if local(ctx, func() error {
			api = m.engineAPI
			source = m.CaptureObservation()
			return nil
		}) != nil {
			return
		}
		poll, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		state := monitor.sample(poll, api, source)
		cancel()
		select {
		case updates <- state:
		case <-ctx.Done():
			return
		}
	}
}

type trayMonitor struct {
	previous      observe.Reading
	checked       time.Time
	issue, paused bool
	failures      int
}

func (t *trayMonitor) sample(ctx context.Context, api engineAPI, source observe.Source) string {
	if source.Read == nil {
		return "error"
	}
	reading, err := source.Read(ctx)
	if err != nil {
		t.failures++
		if t.failures >= 3 || t.issue {
			t.previous = observe.Reading{}
			return "error"
		}
		return "idle"
	}
	if reading.Engine != t.previous.Engine || time.Since(t.checked) >= 8*time.Second {
		var folders []Space
		if api.rest(ctx, "GET", "config/folders", nil, &folders) == nil {
			active, issue, complete := false, false, true
			for i := range folders {
				f := &folders[i]
				if f.Paused || f.MarkerName == pendingMarker {
					continue
				}
				active = true
				api.readFolderStatus(ctx, f)
				if f.Issue != "" {
					issue = true
					break
				}
				if f.State == "" {
					complete = false
					break
				}
			}
			if complete {
				t.paused, t.issue, t.checked = !active, issue, time.Now()
			}
		}
	}
	return t.update(reading)
}

func (t *trayMonitor) update(current observe.Reading) string {
	before := t.previous
	t.previous = current
	t.failures = 0
	if t.issue {
		return "error"
	}
	if t.paused || before.Engine != current.Engine {
		return "idle"
	}
	// Ignore small control/keepalive frames. Baseline each peer separately
	// to avoid flashes on startup, reconnect and counter resets.
	connected := make(map[string]bool, len(before.Links))
	for _, link := range before.Links {
		connected[link.Device] = true
	}
	for _, link := range current.Links {
		if !connected[link.Device] {
			continue
		}
		old, ok := before.Totals[link.Device]
		now := current.Totals[link.Device]
		if ok && (now.In-old.In >= 1024 || now.Out-old.Out >= 1024) {
			return "active"
		}
	}
	return "idle"
}
