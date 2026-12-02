//go:build linux || darwin

package syncthing

import (
	"os"
	"os/exec"
	"syscall"
)

func quiet(cmd *exec.Cmd)       {}
func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
