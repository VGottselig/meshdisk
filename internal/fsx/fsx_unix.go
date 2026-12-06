//go:build unix

package fsx

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func diskUsage(p string) (uint64, uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(p, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bavail * bs, nil
}

// Writable: writable? Also detects volumes mounted read-only (:ro).
func Writable(p string) bool { return unix.Access(p, unix.W_OK) == nil }

// IsMount: is p a mount point of its own (different device than its parent)?
func IsMount(p string) bool {
	a, err := os.Stat(p)
	if err != nil {
		return false
	}
	b, err := os.Stat(filepath.Dir(filepath.Clean(p)))
	if err != nil {
		return false
	}
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return false
	}
	return sa.Dev != sb.Dev || sa.Ino == sb.Ino
}
