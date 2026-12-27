// Package prwatch carries the opencode plugin of pr-watch into the kitt binary:
// kitt writes it where opencode loads plugins from (kitt opencode), so it needs
// no package registry. The plugin imports the steps and the types it shares
// with the Claude Code mod from core/ and types/, so those go along, at the same
// paths beside it.
package prwatch

import "embed"

// Files are the plugin's sources, at their paths in this folder.
//
//go:embed core/parse.ts core/steps.ts types/index.d.ts opencode/host.ts opencode/server.ts opencode/tui.tsx
var Files embed.FS
