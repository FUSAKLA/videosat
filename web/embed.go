// Package web contains the static files of the catalog UI and the admin (part of the binary).
package web

import "embed"

//go:embed diag.html favicon.svg css js diag
var FS embed.FS
