//go:build windows

package procutil

import (
	"os/exec"
	"syscall"
)

const createNoWindow uint32 = 0x08000000

// HideWindow configures a subprocess on Windows to run without creating or flashing a console window.
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
