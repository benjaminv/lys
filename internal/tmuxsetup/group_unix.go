//go:build !windows

package tmuxsetup

import (
	"os/exec"
	"syscall"
)

// ownGroup runs cmd in a process group of its own, which the context's
// end kills whole: a child the script left, as a git clone that hangs,
// would otherwise outlive it.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
