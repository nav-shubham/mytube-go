// Package web embeds the built SvelteKit static frontend.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var embeddedBuild embed.FS

// Dist returns an fs.FS rooted at web/build.
func Dist() (fs.FS, error) {
	return fs.Sub(embeddedBuild, "build")
}
