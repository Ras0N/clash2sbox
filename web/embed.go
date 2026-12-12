package web

import "embed"

//go:embed index.html login.html setup.html forgot.html status.html app.js auth.js style.css
var FS embed.FS
