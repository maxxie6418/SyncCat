package observe

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	processMemory = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	processIO     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")
)

func processUsage(pid int) *Usage {
	if pid <= 0 {
		return nil
	}
	const queryLimitedInformation = 0x1000
	process, err := windows.OpenProcess(queryLimitedInformation, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(process)
	var creation, exit, kernel, user windows.Filetime
	var memory struct {
		Size, Faults uint32
		Values       [8]uintptr
	}
	var counters [6]uint64
	memory.Size = uint32(unsafe.Sizeof(memory))
	usage := Usage{}
	available := false
	if windows.GetProcessTimes(process, &creation, &exit, &kernel, &user) == nil {
		asTicks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
		millis := (asTicks(kernel) + asTicks(user)) / 10000
		usage.CPUMillis = &millis
		available = true
	}
	if result, _, _ := processMemory.Call(uintptr(process), uintptr(unsafe.Pointer(&memory)), uintptr(memory.Size)); result != 0 {
		workingSet := uint64(memory.Values[1])
		usage.WorkingSetBytes = &workingSet
		available = true
	}
	if result, _, _ := processIO.Call(uintptr(process), uintptr(unsafe.Pointer(&counters))); result != 0 {
		usage.ReadBytes, usage.WrittenBytes = &counters[3], &counters[4]
		available = true
	}
	if !available {
		return nil
	}
	return &usage
}
