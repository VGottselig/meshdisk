//go:build windows

package fsx

import (
	"os"

	"golang.org/x/sys/windows"
)

func diskUsage(p string) (uint64, uint64, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0, err
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &free, &total, &totalFree); err != nil {
		return 0, 0, err
	}
	return total, free, nil
}

// Writable: folder without the read-only attribute and with write permission.
func Writable(p string) bool {
	fi, err := os.Stat(p)
	if err != nil {
		return false
	}
	return fi.Mode().Perm()&0o200 != 0
}

// IsMount: on Windows every folder counts (drives instead of mount points).
func IsMount(p string) bool { return true }
