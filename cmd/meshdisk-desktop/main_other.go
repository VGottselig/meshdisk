//go:build !windows && !linux

// The desktop app exists for Windows and Linux only so far; elsewhere use the container (cmd/meshdisk)
// or run cmd/meshdisk with MESHDISK_DESKTOP=1.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "The MeshDisk desktop app is only available for Windows and Linux. "+
		"Elsewhere run meshdisk with MESHDISK_DESKTOP=1.")
	os.Exit(1)
}
