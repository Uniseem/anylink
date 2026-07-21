// Package ui embeds the Control UI static shell (T13 / §18).
// API logic lives in internal/uiapi; this package must not implement FIB/compiler.
package ui

import "embed"

//go:embed index.html
var Static embed.FS
