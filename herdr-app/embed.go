// Package herdrapp carries the herdr app's kitt mod inside the kitt binary:
// `kitt herdr install` writes it into the app's mods folder (docs/principles.md 8).
package herdrapp

import "embed"

// Mod is mods/kitt as the app loads it.
//
//go:embed mods/kitt
var Mod embed.FS

// ModDir is Mod's folder.
const ModDir = "mods/kitt"
