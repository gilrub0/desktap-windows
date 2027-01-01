package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html styles.css app.js manifest.webmanifest icon.svg
var assets embed.FS

// FS returns the embedded static web filesystem for DeskTap's mobile PWA.
func FS() fs.FS {
	return assets
}
