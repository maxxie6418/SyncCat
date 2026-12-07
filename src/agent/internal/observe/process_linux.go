package observe

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func PrivateWorkingSetBytes(pid int) *uint64 {
	if pid <= 0 {
		return nil
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "smaps_rollup"))
	if err != nil {
		return nil
	}
	private := make(map[string]uint64, 2)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" || fields[0] != "Private_Clean:" && fields[0] != "Private_Dirty:" {
			continue
		}
		if kib, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			private[fields[0]] = kib
		}
	}
	if len(private) != 2 {
		return nil
	}
	bytes := (private["Private_Clean:"] + private["Private_Dirty:"]) * 1024
	return &bytes
}

func processUsage(pid int) *Usage {
	if pid <= 0 {
		return nil
	}
	root := filepath.Join("/proc", strconv.Itoa(pid))
	stat, err := os.ReadFile(filepath.Join(root, "stat"))
	if err != nil {
		return nil
	}
	usage := &Usage{}
	if close := strings.LastIndexByte(string(stat), ')'); close >= 0 {
		fields := strings.Fields(string(stat[close+1:]))
		if len(fields) > 12 {
			user, uerr := strconv.ParseUint(fields[11], 10, 64)
			system, serr := strconv.ParseUint(fields[12], 10, 64)
			if uerr == nil && serr == nil {
				// Linux reports process stat counters in USER_HZ (100 on linux/amd64).
				milliseconds := (user + system) * 10
				usage.CPUMillis = &milliseconds
			}
		}
	}
	if memory, err := os.ReadFile(filepath.Join(root, "statm")); err == nil {
		fields := strings.Fields(string(memory))
		if len(fields) > 1 {
			if pages, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				bytes := pages * uint64(os.Getpagesize())
				usage.WorkingSetBytes = &bytes
			}
		}
	}
	if counters, err := os.ReadFile(filepath.Join(root, "io")); err == nil {
		for _, line := range strings.Split(string(counters), "\n") {
			key, value, ok := strings.Cut(line, ":")
			if !ok || key != "read_bytes" && key != "write_bytes" {
				continue
			}
			count, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if err == nil {
				if key == "read_bytes" {
					usage.ReadBytes = &count
				} else {
					usage.WrittenBytes = &count
				}
			}
		}
	}
	return usage
}
