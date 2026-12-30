// Package web embeds the static dashboard page.
package web

import _ "embed"

// IndexHTML is web/index.html, copied into dist/ by `bukbel site`.
//
//go:embed index.html
var IndexHTML []byte
