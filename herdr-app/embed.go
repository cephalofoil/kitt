// Package herdrapp carries kitt's two herdr app mods inside the kitt binary:
// `kitt herdr install` writes them into the app's mods folder (docs/principles.md 8).
package herdrapp

import "embed"

// Mods is mods/kitt (the button, the board, the dialogs) and mods/kitt-sidebar
// (the list of pinned agents and spaces) as the app loads them.
//
//go:embed mods/kitt mods/kitt-sidebar
var Mods embed.FS

// Names are the mods' folders under mods.
var Names = []string{"kitt", "kitt-sidebar"}
