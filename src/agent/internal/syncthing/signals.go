package syncthing

import (
	"slices"
	"sync"
	"time"
)

type IndexHint struct{ Space, Device string }

func (b *ActivityBatch) hint(folder, device string) {
	hint := IndexHint{folder, device}
	if folder != "" && device != "" && len(b.IndexHints) < 8 && !slices.Contains(b.IndexHints, hint) {
		b.IndexHints = append(b.IndexHints, hint)
	}
}

type ScanSample struct {
	Current int64   `json:"current"`
	Total   int64   `json:"total"`
	Rate    float64 `json:"rate"`
	at      time.Time
}
type liveSignals struct {
	mu                   sync.Mutex
	scans                map[string]ScanSample
	recovery, discovered map[string]int64
	listener             int64
}

func newSignals() *liveSignals {
	return &liveSignals{scans: map[string]ScanSample{}, recovery: map[string]int64{}, discovered: map[string]int64{}}
}
func (s *liveSignals) observe(kind string, at time.Time, folder, device, from, to string, sample ScanSample) {
	if s == nil || at.IsZero() || at.After(time.Now().Add(time.Second)) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case "FolderScanProgress":
		if sample.Total > 0 && sample.Current >= 0 && sample.Current <= sample.Total && sample.Rate >= 0 && len(s.scans) < 4096 {
			sample.at = at
			s.scans[folder] = sample
		} else {
			delete(s.scans, folder)
		}
	case "FolderWatchStateChanged":
		if to != "" {
			delete(s.recovery, folder)
		} else if from != "" && len(s.recovery) < 4096 {
			s.recovery[folder] = at.UnixMilli()
		}
	case "DeviceDiscovered":
		if device != "" {
			if len(s.discovered) >= 1024 {
				clear(s.discovered)
			}
			s.discovered[device] = at.UnixMilli()
		}
	case "ListenAddressesChanged":
		s.listener = at.UnixMilli()
	}
}
func (s *liveSignals) decorate(snapshot *Snapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot.ListenerChanged = s.listener
	for i := range snapshot.Devices {
		p := &snapshot.Devices[i]
		p.DiscoveredAt = s.discovered[p.ID]
	}
	for i := range snapshot.Spaces {
		f := &snapshot.Spaces[i]
		if f.Watcher != nil && *f.Watcher && !f.WatchFailed && !f.Paused && f.LocalFiles != nil {
			f.WatchRecovered = s.recovery[f.ID]
		}
		if x, ok := s.scans[f.ID]; ok {
			if f.State == "scanning" && !f.Paused && time.Since(x.at) < 12*time.Second {
				f.Scan = &x
			} else {
				delete(s.scans, f.ID)
			}
		}
	}
}
