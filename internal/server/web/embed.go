// Package web contém a PWA servida pelo próprio binário.
package web

import "embed"

// FS traz o shell da PWA embutido no executável.
//
//go:embed index.html app.js style.css manifest.webmanifest sw.js icon-192.png icon-512.png apple-touch-icon.png qr.html
var FS embed.FS
