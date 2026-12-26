//go:build linux || darwin

package syncthing

import "golang.org/x/sys/unix"

func volumeSpace(dir string) (uint64, uint64, bool) {
	var info unix.Statfs_t
	if unix.Statfs(dir, &info) != nil || info.Bsize <= 0 || info.Blocks == 0 {
		return 0, 0, false
	}
	return info.Bavail * uint64(info.Bsize), info.Blocks * uint64(info.Bsize), true
}
