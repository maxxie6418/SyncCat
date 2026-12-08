package webadmin

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func openFileForRead(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func creationTime(file *os.File, _ os.FileInfo) int64 {
	var stat unix.Statx_t
	if err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_STATX_DONT_SYNC, unix.STATX_BTIME, &stat); err != nil || stat.Mask&unix.STATX_BTIME == 0 {
		return 0
	}
	return time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec)).UnixMilli()
}
