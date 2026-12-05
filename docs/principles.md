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

kitt knows when its state changed (a lane, a server, a proof, a PR, the device) and tells a UI then: `kitt watch --json --since <rev>` waits until the state is no longer `<rev>` and prints the new one. A UI runs it in a loop instead of polling on a timer; the herdr app's `exec` cannot stream, so a wait that ends is the event. Polling is left only for what kitt cannot see change by itself (GitHub, the tracker), and kitt does it once, for every UI, behind a shared cache. A UI stops waiting while it is not seen.

What the herdr app already knows live (agents, spaces, tabs, terminals) the mod reads from the app, never through kitt.

## 4. Native in the host, never a copy of it

kitt joins a host only through that host's documented extension points. In the herdr app that is one mod folder: palette entries, a key, a tab opened with `tab.new {mod}`, dialogs with `openOverlay`, toasts with `notify`. It does not ship a layout, does not clone the app's own mods (the tab bar, the sidebar), and uses nothing beyond `herdr.d.ts`. Where the host has no extension point (the app has none for a button in its tab bar), kitt goes without, rather than copying the host. An app update must not break kitt, and kitt must not hold the person back from the app's own updates.

## 5. The host is replaceable

Everything kitt does with a host goes through one adapter (`herdr_app.go`, `herdr_tui.go`). kitt runs without a UI at all: every action is a command, every state is `--json`. A second host, or a web view for a team later, is one more adapter and one more client of the same contract.

## 6. Configuration lives in the repo

`kitt.toml` in the repo is the configuration: versioned, reviewed, written by `kitt init` or by an agent. A UI may show it, check it (`kitt doctor`) and start `kitt init`; it does not become a second place where settings live.

## 7. A lane ends in proof

An agent's work is done when the change is checked, seen working in the app on the emulator or the phone, recorded as a proof, and handed over as a pull request that says what the proof shows. kitt enforces each step as a gate (`kitt ship` refuses without its checks); people take the last step (`--ready`, the merge).

## 8. Fix the gap, don't skip it

What does not work on Windows (or any platform kitt supports) is fixed, not skipped or left to a note. kitt ships from its own binary, plugins and mods included, not from a registry.
