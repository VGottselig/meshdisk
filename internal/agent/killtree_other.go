//go:build !unix && !windows

package agent

func killTree(int) {}
