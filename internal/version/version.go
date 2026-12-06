// Package version: MeshDisk version number.
//
// Base is set by hand (bigger steps, e.g. "0.2" or "1.0"). The last component is counted
// up automatically by the GitHub build, which sets Version via -ldflags:
//
//	-X github.com/vgottselig/meshdisk/internal/version.Version=0.1.17
package version

// Base: the hand-maintained start of the version number.
const Base = "0.2"

// Version: set at build time; local builds use Base-dev.
var Version = Base + "-dev"
