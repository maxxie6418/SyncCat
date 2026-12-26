package connectivity

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows an entire round trip or a short sample may fit within one
// interrupt-time tick. Use the performance counter for measurements only.
// Socket deadlines and cancellation continue to use the Go monotonic clock.
var (
	probeKernel    = windows.NewLazySystemDLL("kernel32.dll")
	probeCounter   = probeKernel.NewProc("QueryPerformanceCounter")
	probeFrequency = readProbeCounter(probeKernel.NewProc("QueryPerformanceFrequency"))
)

func readProbeCounter(proc *windows.LazyProc) int64 {
	var ticks int64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&ticks))); ok == 0 {
		return 0
	}
	return ticks
}

func probeStopwatch() func() time.Duration {
	start := time.Now()
	first := readProbeCounter(probeCounter)
	return func() time.Duration {
		if ticks := readProbeCounter(probeCounter); ticks > first && first > 0 && probeFrequency > 0 {
			return time.Duration(float64(ticks-first) * float64(time.Second) / float64(probeFrequency))
		}
		return time.Since(start)
	}
}
