package webui

import "embed"

// WebAssets holds the console's own web frontend (web/index.html,
// app.js, style.css), embedded into the built binary so the agent is a
// single file to copy onto a server - no separate assets directory to
// keep in sync.
//
//go:embed all:web
var WebAssets embed.FS
