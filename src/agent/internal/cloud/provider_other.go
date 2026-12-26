//go:build !windows

package cloud

import (
	"os"
	"os/exec"
)

func openCloudBrowser(string) error               { return errCloudAuth }
func hideCloudWindow(*exec.Cmd)                   {}
func openCloudTool(path string) (*os.File, error) { return os.Open(path) }
