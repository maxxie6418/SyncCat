package sharing

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func safeRead(r *os.Root, n string) (*os.File, error) {
	return r.OpenFile(n, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
func singleLink(_ *os.File, st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && s.Nlink == 1
}

// An inode can be reused immediately after rmdir. Bind the grant to the
// filesystem, inode and birth time, never mtime (changes on every addition).
func identity(d *os.Root) (string, error) {
	f, e := d.Open(".")
	if e != nil {
		return "", ErrPath
	}
	defer f.Close()
	return fileIdentity(f)
}
func fileIdentity(f *os.File) (string, error) {
	var st unix.Statx_t
	const mask = unix.STATX_INO | unix.STATX_BTIME
	if unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, mask, &st) != nil || st.Mask&mask != mask {
		return "", ErrPath
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev_major, st.Dev_minor, st.Ino, st.Btime.Sec, st.Btime.Nsec), nil
}
