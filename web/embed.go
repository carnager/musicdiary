// Package web embeds the single page web interface.
package web

import "embed"

//go:embed static
var FS embed.FS
