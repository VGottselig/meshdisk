// Package version: MeshDisk version number.
//
// Released versions get their number from the Git tag (v0.3.0 -> 0.3.0); the release build
// sets Version via -ldflags:
//
//	-X github.com/vgottselig/meshdisk/internal/version.Version=0.3.0
package version

// Base: the hand-maintained start of the version number for local builds.
const Base = "0.4"

// Version: set by the release build; local builds use Base-dev.
var Version = Base + "-dev"
