//go:build !windows

package tunnel

import "os/exec"

func configureCommand(cmd *exec.Cmd) {}
