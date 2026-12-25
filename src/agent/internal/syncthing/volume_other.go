//go:build !windows && !linux

package syncthing

func volumeSpace(string) (uint64, uint64, bool) { return 0, 0, false }
