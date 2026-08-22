// Package webassets contains the production browser bundle.  The panel uses
// this filesystem by default so a binary and its HTML/CSS/JS cannot drift
// apart.  Filesystem assets remain available for local development.
package webassets

import "embed"

// StaticFS is the complete web/static tree, including vendor resources.
//
//go:embed static
var StaticFS embed.FS
