// Package traceviewer embeds the portable Trace viewer for HTTP hosts.
package traceviewer

import "embed"

// Assets contains the same viewer files used for offline inspection.
//
//go:embed index.html viewer.css viewer.js trace-data.js
var Assets embed.FS
