# Principles

How kitt is built, and what every change to it is held against.

## 1. kitt decides, every UI only shows

The Go binary is the whole of kitt: lanes, ports, servers, the device, proofs, checks, PRs, the tracker. A UI (the `kitt dash` TUI, the herdr app's mod, anything later) shows what `kitt … --json` gives it and runs `kitt <command>` for every action. It never:

- calls `gh`, `git`, `adb` or a tracker itself,
- works out a state from raw data (which lane is stale, which action fits a lane, whether a proof is current),
- keeps knowledge kitt does not have.

What a UI needs that kitt does not give yet goes into kitt first, then into the UI. A feature exists when the CLI has it; the UIs follow.

**Why:** two UIs that each decide drift apart (the herdr app mod had no `phone use`, `review` or `ship` when the TUI did), and a UI's code lives on a platform kitt does not control.

## 2. One contract between kitt and its UIs

`--json` output is a contract: versioned (`"v": 1` at the top), documented in `docs/contract.md`, and changed only by adding fields. A field is renamed or dropped only with a new version and both versions served for a while. Tests pin the JSON of every command a UI reads.

## 3. Changes reach a UI as events, not by polling

kitt knows when its state changed (a lane, a server, a proof, a PR, the device) and says so then: `kitt serve` writes the view model to `view.json` (atomically, and only when it changed; an unchanged one every 20 s, so a UI can tell a stopped kitt from a quiet one), and a UI watches that file (`watchFolder` in the herdr app) and reads it when it changes. An act pokes `kitt serve`, so its result is there at once. Polling is left only for what kitt cannot see change by itself (GitHub, the tracker), and kitt does it once, for every UI, behind a shared cache; a UI keeps a slow fallback read in case a watch was lost, and does nothing while the window is not seen.

What the herdr app already knows live (agents, spaces, tabs, terminals) the mod reads from the app, never through kitt.

## 4. Native in the host, never a copy of it

kitt joins a host only through that host's documented extension points, and adds only what is its own. In the herdr app that is one mod (a button, the board, dialogs with `openOverlay`, toasts with `notify`, palette entries, a key) and, where the app offers no other way to put a button beside its tab bar, two nodes of kitt's own in the layout the window shows: the button beside the tab bar, the board beside the work area. kitt never copies the app's own mods (the tab bar, say) or ships a layout of its own, with the one exception below: the app's layouts are read-only, so `kitt herdr install` duplicates the shown one the way the app's own *Duplicate layout* does, adds its two nodes, and takes them out again on `uninstall`; everything else in it stays the app's. With `--no-layout` kitt goes without the button. An app update must not break kitt, and kitt must not hold the person back from the app's own updates.

**The exception: the sidebar's list.** The app lists spaces and agents apart, so every lane stands there twice and the main chat gets lost among the lanes' agents; the app has no way to change that from outside, and one mod cannot load another's files. So kitt brings one list of its own (`mods/kitt-sidebar`, adapted from the app's), and its limits are part of the exception: only this list, not the rest of the sidebar; `--no-sidebar` leaves it out; the app's two lists stay in the layout, hidden, so `uninstall` shows them again as they were; a sidebar someone built is not touched; and when the list cannot be drawn, it names every space and offers the app's own lists.

## 5. The host is replaceable

Everything kitt does with a host goes through one adapter (`herdr_app.go`, `herdr_tui.go`). kitt runs without a UI at all: every action is a command, every state is `--json`. A second host, or a web view for a team later, is one more adapter and one more client of the same contract.

## 6. Configuration lives in the repo

`kitt.toml` in the repo is the configuration: versioned, reviewed, written by `kitt init` or by an agent. A UI may show it, check it (`kitt doctor`, `kitt config test`) and change it, but only through kitt (`kitt config set`), which edits the file as text (its comments and order stay), refuses when the file changed since the UI read it, and keeps a `.bak`. The file stays the one place: a UI keeps no settings of its own beyond how it looks.

## 7. A lane ends with a person who can decide

An agent builds freely; the merge is where kitt is strict. Its work is done when the change is checked and handed over: a pull request, and a test card on the ticket that says what is new, how to try it and what nobody has checked. Evidence is there to help that decision, so it fits the change: tests for logic, a picture where there is something to see, the person's own phone for how it feels. A full proof sheet is made when a person asks for one. People take the last step (`--ready`, the merge).

## 8. Fix the gap, don't skip it

What does not work on Windows (or any platform kitt supports) is fixed, not skipped or left to a note. kitt ships from its own binary, plugins and mods included, not from a registry.
