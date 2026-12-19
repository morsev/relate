package webassets

import "embed"

//go:embed index.html styles.css motion.css app.js data-drawer.js motion.js manifest.webmanifest wasm_exec.js main.wasm icon.svg fonts/*
var FS embed.FS
