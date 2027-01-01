package tunnel

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func configureCommand(cmd *exec.Cmd) {
	if cmd.Path == "/usr/local/bin/cloudflared" {
		exe, _ := os.Executable()
		cmd.Path = filepath.Join(filepath.Dir(exe), "cloudflared.exe")
		cmd.Args[0] = cmd.Path
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
