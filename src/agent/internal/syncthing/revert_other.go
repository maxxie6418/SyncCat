//go:build !windows

package syncthing

import "os"

func isRevertLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
