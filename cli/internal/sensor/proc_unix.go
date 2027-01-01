//go:build !windows

package sensor

import (
	"os/exec"
	"syscall"
)

// ownGroup starts a stage's command in a process group of its own and, when
// the stage is cut — its timeout, the run cancelled —, kills the group: the
// shell and everything it started.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
