package webadmin

import (
	"os"
	"syscall"
	"time"
)

func creationTime(_ *os.File, info os.FileInfo) int64 {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || data.CreationTime == (syscall.Filetime{}) {
		return 0
	}
	return time.Unix(0, data.CreationTime.Nanoseconds()).UnixMilli()
}
