package protolab

import (
	"embed"
	"io/fs"
)

// webFS holds the Protolab web UI: the pages, styles, scripts and the
// local fabric.js build. It is served as the app's frontend, so the page and
// its bound Protolab service share one origin without a loopback server.
//
//go:embed web
var webFS embed.FS

// Files returns the embedded web UI rooted at the Protolab pages.
func Files() fs.FS {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	return sub
}
