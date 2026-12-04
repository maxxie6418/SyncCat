//go:build !windows

package observe

func processUsage(int) *Usage { return nil }
