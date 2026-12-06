# Plan: kitt in the herdr app, native

kitt is the agentic SDLC engine (lanes: a worktree per ticket, with its ports, agent and proof); the herdr app is where it is seen and driven. This plan follows docs/principles.md; the contract between the two is docs/contract.md.

## Phase 1: kitt as a proper herdr app mod (done on `feat/herdr-app-mod`)

Built after two models that already work in the app: Solvo Guss (a daemon writes the view, the mod draws it and calls back with ids, a Settings dialog over the engine's config) and skillshare's mod (its own button beside the tab bar, added to a duplicate of the shipped layout, with nothing of the app's copied).

**kitt (Go), the engine decides everything:**
- `kitt view` / `kitt serve`: the whole board as one view model (`viewmodel.go`, pure, golden-tested) in `<kitt home>/ui/view.json`, written atomically and only on change, with a keep-alive (`serve.go`).
- `kitt act`: every action by the id the view gave it; prompts, confirmation and `--force` after a refused remove; backlog and new-lane menus; the phone's link as a QR code (`act.go`).
- `kitt config get/set/test`: the schema of `kitt.toml`, text-level edits that keep comments, an etag against lost updates, `.bak`; the checks behind Settings' Test (`configcmd.go`).
- `kitt herdr install/uninstall`: the mod from this binary (`go:embed`), the two layout nodes, the key; migrates kitt's old setup (its own layout, its copy of the tab bar) aside (`herdr_install.go`).
- `herdr-app` and `hc` are found in their install folders when they are not on the PATH (Windows, `tools.go`).

**The mod (`herdr-app/mods/kitt`), thin:**
- `model.js`, `settings.js`: pure logic (parse, keys, selection, columns, act arguments, the settings draft), tested with `node --test herdr-app/tests` against kitt's golden view.
- `ui.js`: the look (Guss's: proportional UI font, tiles, rounded rows, pills, key caps, ring spinners, theme colours only).
- `main.js`: the views by `props().view`: the button (counts what needs you, swaps the board in and out), the board, the launcher behind `mod.open` (`ctrl-shift-j`, the palette), the dialogs (a row's menu with agent kinds, prompt and confirmation; new lane, typed or from the backlog; the phone), Settings (kitt itself, the repo's sections, Test).
- It finds kitt through `kitt.json` (written by the installer), watches `view.json`, starts `kitt serve` when it is not running, toasts when more lanes need you (one copy does), goes back to the terminals when a tab or space is picked.

**Checked live** (herdr-app 0.1.20, Windows): `herdr-app check`, the install on a real config (`main` → `main-kitt`), the board, a row's menu and Settings with real lanes; the app reports no errors.

## Next in phase 1

- Drive every dialog once by hand in the app: new lane (input and backlog), a prompt, remove with confirmation and force, the phone with its QR code, a Settings edit and save, Test.
- `kitt dash` (the TUI) to draw from the same view model, so both UIs show the same thing by construction.
- A `preview.png` for the mod.

## Later phases (direction)

- **Phase 2, the SDLC as a state machine in kitt:** ticket → lane → agent → checks → proof → PR → review → ready → merged; each step a gate kitt enforces, each lane showing its step and what blocks the next; the actions follow from the step. The view model carries it (add-only), the mod draws it.
- **Phase 3, configuration from the app:** `kitt init --agent` started from Settings for a repo without `kitt.toml`; `kitt detect`'s findings offered beside the fields.
- **Phase 4, beyond one machine:** the same contract served to a web view for a team (proofs to review, the backlog, lanes across machines); a second client, not a second kitt.

## Open questions

1. **The layout duplicate.** The app offers no other place for a button beside its tab bar, so kitt adds its two nodes to a duplicate of the shipped layout. A duplicate is not updated with the app: after an app update that changes `main`, `kitt herdr uninstall && kitt herdr install` takes the new one. Worth asking the app for a documented tab-bar slot.
2. **`exec` env.** The mod passes `--herdr=app` as a flag; `kitt serve --detach` passes it on as `KITT_HERDR`.
