package observe

import "time"

// ResourceHour summarizes valid intervals only. It is kept in memory, separate
// from both the regular network log and the opt-in diagnostic export.
type ResourceHour struct {
	At      int64    `json:"at"`
	Seconds float64  `json:"seconds"`
	CPU     *float64 `json:"cpu,omitempty"`
	Memory  *float64 `json:"memory,omitempty"`
	Read    *float64 `json:"read,omitempty"`
	Write   *float64 `json:"write,omitempty"`
}

type ResourceTrend struct {
	Hours []ResourceHour `json:"hours"`
	Mean  ResourceHour   `json:"mean"`
}

type resourceSample struct {
	at     time.Time
	engine time.Time
	usage  *Usage
}

type resourceHistory struct{ samples []resourceSample }

func (h *resourceHistory) due(now time.Time) bool {
	if len(h.samples) == 0 {
		return true
	}
	previous := h.samples[len(h.samples)-1].at
	return now.UnixMilli() < previous.UnixMilli() || now.Sub(previous) >= time.Minute
}

func (h *resourceHistory) add(now, engine time.Time, usage *Usage) *ResourceTrend {
	samples := h.samples
	if len(samples) > 0 && now.UnixMilli() <= samples[len(samples)-1].at.UnixMilli() {
		samples = nil
	}
	cutoff := now.Add(-24 * time.Hour)
	for len(samples) > 0 && samples[0].at.Before(cutoff) {
		samples = samples[1:]
	}
	samples = append(samples, resourceSample{now, engine, usage})
	h.samples = samples
	// Reject intervals with missing counters or engine restarts independently per metric.
	type total struct{ sum, seconds float64 }
	type bucket struct {
		seconds float64
		metrics [4]total
	}
	var bins [25]bucket
	for i := 1; i < len(samples); i++ {
		a, b := samples[i-1], samples[i]
		seconds := float64(b.at.UnixMilli()-a.at.UnixMilli()) / 1000
		if seconds <= 0 || seconds > 90 || a.engine.IsZero() || a.engine != b.engine || a.usage == nil || b.usage == nil {
			continue
		}
		idx := (b.at.UnixMilli() - cutoff.UnixMilli() - 1) / 3600000
		if idx < 0 || idx >= 24 {
			continue
		}
		bin := &bins[idx]
		bin.seconds += seconds
		delta := func(n int, start, end *uint64, scale float64) {
			if start == nil || end == nil || *end < *start {
				return
			}
			bin.metrics[n].sum += float64(*end-*start) * scale
			bin.metrics[n].seconds += seconds
		}
		delta(0, a.usage.CPUMillis, b.usage.CPUMillis, 0.1)
		if b.usage.WorkingSetBytes != nil {
			bin.metrics[1].sum += float64(*b.usage.WorkingSetBytes) * seconds
			bin.metrics[1].seconds += seconds
		}
		delta(2, a.usage.ReadBytes, b.usage.ReadBytes, 1)
		delta(3, a.usage.WrittenBytes, b.usage.WrittenBytes, 1)
	}
	for _, bin := range bins[:24] {
		bins[24].seconds += bin.seconds
		for n, m := range bin.metrics {
			bins[24].metrics[n].seconds += m.seconds
			bins[24].metrics[n].sum += m.sum
		}
	}
	hours := make([]ResourceHour, 25)
	for i, bin := range bins {
		hour := &hours[i]
		hour.At = cutoff.Add(time.Duration(i) * time.Hour).UnixMilli()
		hour.Seconds = bin.seconds
		for n, field := range []**float64{&hour.CPU, &hour.Memory, &hour.Read, &hour.Write} {
			if v := bin.metrics[n]; v.seconds > 0 {
				mean := v.sum / v.seconds
				*field = &mean
			}
		}
	}
	return &ResourceTrend{Hours: hours[:24], Mean: hours[24]}
}
