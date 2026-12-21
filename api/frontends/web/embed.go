// Package webui embeds the built React app. Build it with `make web` before
// `go build`; the .gitkeep file lets the package compile before the first build.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built app rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) //nolint:forbidigo // the embed directive guarantees dist exists, so this cannot happen
	}
	return sub
}
