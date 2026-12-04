//go:build !windows && !linux

package observe

func processUsage(int) *Usage { return nil }
