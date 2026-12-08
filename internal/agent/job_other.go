//go:build !windows

package agent

import "os"

// bindToMeshDisk: only needed on Windows (see job_windows.go).
func bindToMeshDisk(*os.Process) {}
