//go:build !linux

package agent

import "os/exec"

// dieWithParent: Linux only (see child_linux.go); Windows uses a job object (job_windows.go).
func dieWithParent(*exec.Cmd) {}
