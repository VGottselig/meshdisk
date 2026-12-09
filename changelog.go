// Package meshdisk: files from the repository root that ship inside the program.
package meshdisk

import _ "embed"

// Changelog: CHANGELOG.md (English), shown in the web UI under Settings → Updates.
//
//go:embed CHANGELOG.md
var Changelog string

// ChangelogDE: CHANGELOG.de.md (German).
//
//go:embed CHANGELOG.de.md
var ChangelogDE string
