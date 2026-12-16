//go:build windows

package runner

import (
	"os/exec"
	"strconv"

	"github.com/frontier-reapers/go-ghostprotocol/procutil"
)

func configureCmd(cmd *exec.Cmd) {
	procutil.HideWindow(cmd)
}

func killProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	tk := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	procutil.HideWindow(tk)
	if err := tk.Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}
