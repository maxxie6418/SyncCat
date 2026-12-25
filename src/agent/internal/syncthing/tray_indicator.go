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
		if state != "error" {
			_, network := localNetwork(nil)
			if network != "online" && !(network == "unknown" && state == "issue") {
				state = network
			}
		}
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
		if t.failures >= 3 {
			t.previous = observe.Reading{}
			return "error"
		}
		if t.issue {
			return "issue"
		}
		return "unknown"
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
		return "issue"
	}
	if current.Waiting {
		return "waiting"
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
	var upload, download bool
	for _, link := range current.Links {
		if !connected[link.Device] {
			continue
		}
		old, ok := before.Totals[link.Device]
		now := current.Totals[link.Device]
		if !ok || now.In < old.In || now.Out < old.Out {
			continue
		}
		// A one-way transfer also carries block requests in reverse. Suppress
		// small reverse traffic per peer, never across unrelated devices.
		in, out := now.In-old.In, now.Out-old.Out
		upload = upload || (out >= 1024 && out >= in/100)
		download = download || (in >= 1024 && in >= out/100)
	}
	switch {
	case upload && download:
		return "active"
	case upload:
		return "upload"
	case download:
		return "download"
	default:
		return "idle"
	}
}
