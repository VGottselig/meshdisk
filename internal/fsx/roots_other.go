//go:build !windows

package fsx

import "os"

// Roots: home folder and the file system root.
func Roots() []Root {
	out := []Root{}
	if h, err := os.UserHomeDir(); err == nil {
		out = append(out, Root{"Home", h})
	}
	return append(out, Root{"/", "/"})
}
