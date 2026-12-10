//go:build unix

package codeintel

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in its own process group and makes context cancellation
// kill the whole group: git's helper processes (and a language server's
// children) die with the command instead of holding its pipes open.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
