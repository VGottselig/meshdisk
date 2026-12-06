//go:build !unix && !windows

package fsx

import "errors"

func diskUsage(p string) (uint64, uint64, error) { return 0, 0, errors.New("not supported") }

func Writable(p string) bool { return true }

func IsMount(p string) bool { return true }
