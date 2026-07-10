// Package web holds the static browser assets (compiled CSS and the client JS)
// and embeds them into the binary. Embed directives are relative to this
// package directory, so the assets live alongside this file.
package web

import "embed"

// Assets is the embedded static file tree served under /static/.
// app.css is produced by tailwind/build.sh; cls.js is the browser client.
//
//go:embed app.css cls.js
var Assets embed.FS
