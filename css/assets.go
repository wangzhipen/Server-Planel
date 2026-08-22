// Package legacyassets contains the two legacy-compatible stylesheets still
// referenced by the server-rendered shell.
package legacyassets

import "embed"

// FS is rooted at the css directory.
//
//go:embed styles.css v3.css
var FS embed.FS
