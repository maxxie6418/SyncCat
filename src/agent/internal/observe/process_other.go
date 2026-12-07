//go:build !windows && !linux

package observe

func PrivateWorkingSetBytes(int) *uint64 { return nil }

func processUsage(int) *Usage { return nil }
