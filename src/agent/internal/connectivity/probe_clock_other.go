//go:build !windows

package connectivity

import "time"

func probeStopwatch() func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}
