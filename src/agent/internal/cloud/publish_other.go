//go:build !windows

package cloud

import "os"

func publishNew(from, to string, folder bool) error {
	if folder {
		return os.Rename(from, to)
	}
	return os.Link(from, to)
}
