//go:build windows

package fsx

import (
	"os"
	"path/filepath"
)

// Roots: home folder and the drives that exist (C:\, D:\ …).
func Roots() []Root {
	out := []Root{}
	if h, err := os.UserHomeDir(); err == nil {
		out = append(out, Root{"Home (" + filepath.Base(h) + ")", h})
	}
	for c := 'A'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, Root{d, d})
		}
	}
	return out
}
