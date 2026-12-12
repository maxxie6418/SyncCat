//go:build !windows

package webadmin

import "os"

func newExportFile(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

func finishExportFile(file *os.File) error    { return file.Close() }
func publishExport(name, target string) error { return os.Link(name, target) }
