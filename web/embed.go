package web

import "embed"

// FS contains the local SPA, xterm.js and all other static assets.
//
//go:embed all:static
var FS embed.FS
