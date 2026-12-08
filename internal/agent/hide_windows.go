//go:build windows

package agent

import (
	"os/exec"
	"syscall"
)

// hideWindow: child processes (Syncthing) without a console window – the desktop app has none.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
