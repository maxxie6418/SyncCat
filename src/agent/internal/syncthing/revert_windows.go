package syncthing

import (
	"os"
	"syscall"
)

// Junctions can appear as ordinary directories in FileMode.
func isRevertLink(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.Mode()&os.ModeSymlink != 0
}
