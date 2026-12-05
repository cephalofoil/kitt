# Plan: kitt in the herdr app, native

Branch `feat/herdr-app-mod`, from `99b1295` (`feat/review-lane`: the phone relay, `kitt phone use`, `kitt review`; the build that runs now). Measured against `docs/principles.md`.

## Where it stands

`herdr-app/` holds three pieces, and two of them break principle 4:

| Piece | What it is | Problem |
|---|---|---|
| `layouts/kitt.json` | a clone of the app's `main` layout (0.1.16), its tab block wrapped in a stack `view` that swaps the terminals for the dashboard | The app is at 0.1.20, and its `main` is now built from `sheet-side` / `sheet-tabs` / `sheet-pane` with new options. Clones are never updated, so anyone on the kitt layout loses every fix and look the app ships. |
| `mods/kitt-tabs` | a `mod.clone` of the old `tabs` bar plus a kitt button | It copies window buttons and panel logic out of a mod the app no longer uses. |
| `mods/kitt` (969 lines) | the dashboard and its dialogs | It works, but it decides things itself (principle 1). |

Where `mods/kitt` decides instead of kitt:

- `laneOpenings`, `newOpenings` and `takeover` work out which actions fit a lane. `dash.go` already does this, so the logic exists twice.
- It calls `gh pr list` every 90 s and `gh pr view --web` itself.
- It has no `phone use`, `review` or `ship`. The TUI and the CLI have them, which is the drift principle 1 exists to stop.
- It polls `kitt ls` every 20 s, plus a 300 ms pump for a request queue that only exists so long calls survive a closing dialog. `cx.spawn(…, {owner: null})` does that already.

## What the app allows (`~/.config/herdr-app/AGENTS.md`, `herdr.d.ts`; app 0.1.20)

- **No extension point for a button in the app's tab bar, title bar or sidebar.** `sheet-tabs` draws only the `files` / `changes` panel buttons it knows about (`shared("workspace.panels")`). better-sidebar (munza/herdr-mods) does not get around this either: it changes a block in a layout the person owns, which is a clone. A kitt button in the shipped bar would need a layout clone, so we leave it out.
- **Native ways in:**
  - `mod.json` `palette` entries.
  - A key in `keys.json` `global`.
  - `tab.new {space, name, mod, props}`: a full-size tab whose only pane is a mod. It shows in the app's own tab bar, gets its header, splits, zooms, and is saved with its tab.
  - `openOverlay` for dialogs.
  - `notify({…, action})` for toasts that open kitt.
  - `space.move` to put a space at the top of the sidebar.
- **`exec`** buffers its output and has no streaming, no stdin and no env. It times out after at most 10 minutes. Network sockets from a mod are unverified, so we do not use them.
- **Installing** means copying `mods/<name>/`, merging keys and running `herdr-app check`. The app has no registry.

## Phase 1: kitt rebuilt as a proper herdr app mod

Goal: kitt is one folder `mods/kitt/`, installed by `kitt`. The person keeps the app's own `main` layout. The dashboard is a kitt space at the top of the sidebar, holding a kitt tab, opened by key, palette or toast. Everything the dashboard shows and offers comes from kitt.

### 1.1 kitt gives the UI everything it shows (Go)

- **`kitt ls --json` becomes the dashboard's one snapshot**, documented in `docs/contract.md`:
  - `{"v": 1, "rev": "<hash>", "header": {…}, "lanes": […], "prs": […], "repos": […]}`
  - `header`: lane count, the emulator's lane, the phone's lane and whether the phone is connected, who holds the stack.
  - `prs`: the open pull requests without a lane, from kitt's shared cache (see 1.2). The mod no longer calls `gh`.
  - `repos`: what `kitt repo list --json` gives now, so the mod needs one call.
- **Every lane carries its actions:** `actions: [{id, key, label, args, enabled, why}]`.
  - These are the dashboard's keys: enter, e, h, o, g, i, u, d, c, p, x.
  - They include `phone use`, `review`, `ship` and `prove` wherever they fit.
  - Each one also carries the open dialog's openings, including the takeover with `--force` and the `--with opencode` variants.
- **The TUI `dash.go` and the mod read the same function.** That puts `laneOpenings` / `newOpenings` / `takeover` in Go once and deletes them from JS.
- **`kitt new --options --json <input>`** returns the openings for a new lane: an issue or a name, the repo, the held stack.
- **Golden tests** pin the JSON (`contract_test.go`).

### 1.2 Events instead of polling (Go)

- **`kitt watch --json --since <rev> [--timeout 9m]`** prints the snapshot as soon as its `rev` differs from `<rev>`, or the same one when the timeout runs out.
  - Inside, kitt watches its state folder (lanes, servers, proofs, phone, the emulator lease) and the worktrees' `.git` HEADs and indexes.
  - It reads GitHub at most every 60 s through a cache under kitt's home. All UIs and all watchers share that cache.
- **Every command that changes state** writes a stamp into the state folder, so a waiting watch wakes at once.

### 1.3 The mod, from scratch (`herdr-app/mods/kitt/`)

```
mods/kitt/
  mod.json        place none, focusable, overlay (headless launcher), palette
  main.js         picks the view from props: launcher | dash | dialog
  dash.js         the dashboard: header, lanes, PRs, legend (render only)
  dialog.js       open / new / prompt / backlog / remove / phone
  data.js         the watch loop, kitt calls, the visibility gate
  ui.js           wordmark, dots, chips, rows (theme() colors only)
  *.svg
  RECIPE.md, preview.png   for herdr.dev/mods
```

- **Launcher:**
  - `mod.open:kitt`, from the key `ctrl-shift-j`, the palette or a toast, opens a headless copy.
  - If a `kitt` pane exists, the copy selects its space and tab.
  - Otherwise it makes the `kitt` space and moves it to the top of the sidebar (`space.move {index: 0}`). It then opens the dashboard there with `tab.new {space, name: "kitt", mod: "kitt", props: {view: "dash"}}` and closes the shell tab the new space started with.
  - The copy closes itself after that.
- **Palette entries:**
  - kitt: lanes
  - kitt: new lane
  - kitt: backlog
  - kitt: review a PR
  - kitt: phone. Each one opens the dashboard and its dialog.
- **Data:**
  - A loop of `kitt --herdr=app watch --json --since rev` (`cx.spawn`, timeout 590 s).
  - It pauses while `window()?.visible` is false and resumes when the window shows again.
  - Agent states come live from `agents()`; the mod never asks kitt about them.
- **Actions:** the mod renders `lane.actions` and runs `kitt <args>` with `cx.spawn(…, {owner: null})`, so a call survives its dialog closing. This removes the request queue and the pump.
- **Keyboard:** `focusable`; on `nextCommand() === "focus"` the mod focuses its handle. No retry timers.
- **Toasts** (`notify`, action `mod.open:kitt`): an agent in a lane needs you, a proof failed, a PR's checks failed. They appear once per change, and kitt says which changes count (`events` in the snapshot).
- **Looks:** the TUI's columns and marks as they are now in `RECIPE.md`. Phone and review are new.

### 1.4 kitt installs it (Go, principle 8)

- **`kitt herdr install`** does the following:
  - writes the embedded `mods/kitt/` (`go:embed`) into the app's home (`$HERDR_APP_HOME`, else `~/.config/herdr-app`);
  - refuses a `mods/kitt` it did not write itself, recognized by a stamp file;
  - merges `"ctrl-shift-j": "mod.open:kitt"` into `keys.json` `global`, asking first if the key is taken;
  - runs `herdr-app check`.
- **`kitt herdr uninstall`** reverses that.
- **`kitt doctor`** warns when the installed mod is older than the binary. `kitt herdr install` brings it up to date.
- **Migration from the old setup:**
  - `install` moves `layouts/kitt.json` and `mods/kitt-tabs` aside as `*.kitt-old-<time>` and removes the `layout:kitt` keys.
  - If the kitt layout is the one in use, it runs `layout.switch main`.
  - It asks before each of these, and `--yes` skips the asking.
- **`kitt dash --workspace` with the app** opens the kitt tab through the launcher instead of a space running the TUI in a terminal.

### 1.5 Removed

- `herdr-app/layouts/`
- `herdr-app/mods/kitt-tabs/`
- the README's copy-by-hand install
- the `layout:kitt` key

### 1.6 Done when

- `go test ./...` passes, including the contract's golden files and the `actions` of a lane in every state that `dash_test.go` covers.
- `herdr-app check mods/kitt` passes.
- In the app, on the shipped `main` layout:
  - `ctrl-shift-j` and the palette open the kitt space at the top of the sidebar with the dashboard tab, and a second press goes back to it.
  - ↓ works without a click.
  - Every key does what the TUI's does, including `h` → `phone use` and the review lane.
  - A new lane shows up without a refresh, within a second of `kitt new` in a terminal.
  - Switching to another tab and back keeps the selection.
  - An app restart keeps the kitt tab.
- No `gh`, `git` or `adb` in the mod's code. `grep exec( mods/kitt` finds only `kitt`.
- `kitt herdr install` on this machine replaces the old layout setup, and `ctrl-alt-shift-escape` is never needed.
- `herdr-app shot` of the dashboard goes into `preview.png`, and `RECIPE.md` is written from the real files.

### Order of work

1. Contract: `ls --json` v1 with `header`, `prs`, `repos`, `actions`, and the golden tests. The TUI reads `actions` from the same function.
2. The `kitt watch` long-poll, the state stamps and the GitHub cache.
3. The mod: launcher and data first, then the dashboard, then the dialogs.
4. `kitt herdr install` / `uninstall` / doctor, and the migration.
5. Remove the old pieces, then write the README, `RECIPE.md` and the preview.
6. Live test in the app, then build the binary and replace `~/.local/bin/kitt.exe`, keeping the old one as `kitt.exe.bak-before-mod`.

## Later phases (direction, not yet planned in detail)

- **Phase 2, the SDLC as a state machine in kitt:**
  - ticket → lane → agent → checks → proof → PR → review → ready → merged.
  - Each step is a gate kitt enforces; each lane shows which step it is on and what blocks the next.
  - `actions` follow from the step.
- **Phase 3, configuration:**
  - a `kitt doctor` / `kitt detect` view in the mod;
  - `kitt init --agent` started from there, writing `kitt.toml` (principle 6);
  - no settings editor of its own.
- **Phase 4, beyond one machine:**
  - the same contract served to a web view for a team (proofs to review, the backlog, lanes across machines);
  - a second client, not a second kitt.

## Open questions

1. **Where the dashboard opens.** Planned: a `kitt` space at the top of the sidebar. The other way is a kitt tab in whichever space is shown. A space only for a mod tab is untested; if the app does not keep it, the fallback is that tab.
2. **A button in the tab bar** is not possible without a layout clone (see above). The plan goes without it: key, palette and toasts instead.
3. **`exec` env** is unverified. The mod keeps passing `--herdr=app` as a flag.
