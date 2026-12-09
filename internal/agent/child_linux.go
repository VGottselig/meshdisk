//go:build linux

package agent

import (
	"os/exec"
	"syscall"
)

// dieWithParent: Syncthing gets SIGTERM from the kernel when MeshDisk ends – also on a crash
// or kill -9 (Syncthing's monitor then stops its child as well).
func dieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
}
