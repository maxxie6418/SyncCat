package observe

import "time"

type Link struct {
	Device, Key, Channel, Path string
	In, Out                    int64
}

type Reading struct {
	Waiting bool // At least one unpaused peer, none connected.
	Engine  time.Time
	Links   []Link
	Totals  map[string]Counters
}

type Counters struct{ In, Out int64 }

// Record is the allowlist for local storage and export. Device is replaced with
// a local pseudonym before a record reaches storage.
type Record struct {
	At         int64  `json:"at"`
	Kind       string `json:"kind"`
	Device     string `json:"device,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Path       string `json:"path,omitempty"`
	Reason     string `json:"reason,omitempty"`
	In         int64  `json:"inBytes,omitempty"`
	Out        int64  `json:"outBytes,omitempty"`
	IntervalMS int64  `json:"intervalMs,omitempty"`
	Agent      *Usage `json:"agent,omitempty"`
	Engine     *Usage `json:"engine,omitempty"`
}

type Usage struct {
	CPUMillis       *uint64 `json:"cpuMillis,omitempty"`
	WorkingSetBytes *uint64 `json:"workingSetBytes,omitempty"`
	ReadBytes       *uint64 `json:"readBytes,omitempty"`
	WrittenBytes    *uint64 `json:"writtenBytes,omitempty"`
}

func ProcessUsage(pid int) *Usage { return processUsage(pid) }

type Path struct {
	Device  string `json:"deviceId"`
	Channel string `json:"channel"`
	Path    string `json:"path"`
}

type Session struct {
	Device  string `json:"deviceId"`
	Started int64  `json:"startedAt"`
	Expires int64  `json:"expiresAt"`
}

type SessionEnd struct {
	At     int64  `json:"at"`
	Reason string `json:"reason"`
}

type Status struct {
	Resources *ResourceTrend            `json:"resources,omitempty"`
	At        int64                     `json:"at,omitempty"`
	Paths     []Path                    `json:"paths"`
	Gap       string                    `json:"gap,omitempty"`
	WriteGap  bool                      `json:"writeGap"`
	Disabled  bool                      `json:"disabled"`
	Session   *Session                  `json:"session,omitempty"`
	LastEnd   *SessionEnd               `json:"lastEnd,omitempty"`
	Retention map[string]RetentionLimit `json:"retention,omitempty"`
}

type RetentionLimit struct {
	Days  int   `json:"days"`
	Bytes int64 `json:"bytes"`
}

type Tracker struct {
	at, engine time.Time
	links      map[linkKey]Link
	totals     map[string]Counters
}

type linkKey struct{ device, connection string }

func (t *Tracker) update(at time.Time, reading Reading, maxInterval time.Duration) (records []Record, paths []Path) {
	paths = []Path{}
	when := at.UnixMilli()
	elapsed := at.Sub(t.at)
	wallElapsed := when - t.at.UnixMilli()
	if !t.at.IsZero() && (t.engine != reading.Engine || elapsed <= 0 || elapsed > maxInterval || wallElapsed <= 0 || wallElapsed > maxInterval.Milliseconds()) {
		records = append(records, Record{At: when, Kind: "gap", Reason: "sample_boundary"})
		t.links = nil
		t.totals = nil
	}
	current := make(map[linkKey]Link, len(reading.Links))
	counted := make(map[string]Counters)
	for _, link := range reading.Links {
		key := linkKey{link.Device, link.Key}
		if _, exists := current[key]; exists {
			continue
		}
		current[key] = link
		paths = append(paths, Path{Device: link.Device, Channel: link.Channel, Path: link.Path})
		record := Record{At: when, Device: link.Device, Channel: link.Channel, Path: link.Path}
		previous, seen := t.links[key]
		if !seen {
			record.Kind = "connected"
			records = append(records, record)
			continue
		}
		delete(t.links, key)
		if previous.Channel != link.Channel || previous.Path != link.Path {
			record.Kind = "path_changed"
			records = append(records, record)
			if previous.Channel != link.Channel {
				record.Channel = "unknown"
			}
			record.Path = "unknown"
		}
		if link.In < previous.In || link.Out < previous.Out {
			record.Kind, record.Reason = "gap", "counter_reset"
			records = append(records, record)
			continue
		}
		record.In, record.Out = link.In-previous.In, link.Out-previous.Out
		if record.In != 0 || record.Out != 0 {
			record.Kind, record.IntervalMS = "traffic", elapsed.Milliseconds()
			records = append(records, record)
			bytes := counted[link.Device]
			counted[link.Device] = Counters{In: bytes.In + record.In, Out: bytes.Out + record.Out}
		}
	}
	for _, missing := range t.links {
		records = append(records, Record{At: when, Kind: "disconnected", Device: missing.Device, Channel: missing.Channel, Path: missing.Path})
	}
	for device, current := range reading.Totals {
		previous, known := t.totals[device]
		if !known {
			continue
		}
		attributed := counted[device]
		in, out := max(0, current.In-previous.In-attributed.In), max(0, current.Out-previous.Out-attributed.Out)
		if in != 0 || out != 0 {
			records = append(records, Record{At: when, Kind: "traffic", Device: device, Channel: "unknown", Path: "unknown", In: in, Out: out, IntervalMS: elapsed.Milliseconds()})
		}
	}
	t.links, t.totals, t.at, t.engine = current, reading.Totals, at, reading.Engine
	return records, paths
}
