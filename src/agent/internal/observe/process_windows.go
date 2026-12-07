package observe

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	processMemory   = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	queryWorkingSet = windows.NewLazySystemDLL("psapi.dll").NewProc("QueryWorkingSet")
	processIO       = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")
)

func PrivateWorkingSetBytes(pid int) *uint64 {
	if pid <= 0 {
		return nil
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(process)

	// PROCESS_MEMORY_COUNTERS_EX2 places the private working set after the
	// existing memory counters, including the private commit size.
	var memory struct {
		Size, Faults          uint32
		Counters              [9]uintptr
		PrivateWorkingSetSize uintptr
		SharedCommitUsage     uint64
	}
	memory.Size = uint32(unsafe.Sizeof(memory))
	const unavailable = ^uintptr(0)
	memory.PrivateWorkingSetSize = unavailable
	result, _, _ := processMemory.Call(uintptr(process), uintptr(unsafe.Pointer(&memory)), uintptr(memory.Size))
	if result != 0 && memory.PrivateWorkingSetSize != unavailable {
		bytes := uint64(memory.PrivateWorkingSetSize)
		return &bytes
	}
	return privateResidentPages(pid)
}

func privateResidentPages(pid int) *uint64 {
	// Earlier Windows builds expose residency through the per-page API.
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(process)
	const entrySize = unsafe.Sizeof(uintptr(0))
	const shared = 1 << 8 // PSAPI_WORKING_SET_BLOCK.Shared.
	entries := make([]uintptr, 1)
	for range 3 {
		result, _, err := queryWorkingSet.Call(uintptr(process), uintptr(unsafe.Pointer(&entries[0])), uintptr(len(entries))*entrySize)
		count := entries[0]
		if result != 0 && count < uintptr(len(entries)) {
			var privatePages uint64
			for _, entry := range entries[1 : count+1] {
				if entry&shared == 0 {
					privatePages++
				}
			}
			bytes := privatePages * uint64(os.Getpagesize())
			return &bytes
		}
		const spareEntries = 257
		if err != windows.ERROR_BAD_LENGTH || count < uintptr(len(entries)) || count > uintptr(^uint32(0))/entrySize-spareEntries {
			return nil
		}
		entries = make([]uintptr, count+spareEntries)
	}
	return nil
}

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
