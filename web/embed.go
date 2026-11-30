// Package web holds the browser assets that are embedded in the binary.
package web

import "embed"

// Static contains the built frontend. Run `make assets` to produce it.
//
//go:embed all:static
var Static embed.FS
