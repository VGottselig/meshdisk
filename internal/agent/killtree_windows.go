//go:build windows

package agent

import (
	"os/exec"
	"strconv"
)

// killTree: end a process and all its children (taskkill /T).
func killTree(pid int) {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	hideWindow(cmd)
	_ = cmd.Run()
}
