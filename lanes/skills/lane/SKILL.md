---
name: lane
description: Work inside a kitt lane — a worktree with its own ports and a shared emulator. Use when `kitt env` works in the current directory, when asked to prove a change in the app, or when a dev server, Metro port or the emulator is involved in a repo that has a kitt.toml.
---

# Working in a kitt lane

A lane is one checkout of the repo for one ticket. Several lanes run side by side, so nothing here is on its default port and the emulator is shared.

## Know where you are

```bash
kitt env        # this lane's name, slot and the port of each app
kitt status     # the same, plus who holds the stack and which database the lane's env files point at
```

`kitt status` works in any lane and in the main checkout. There is no other status command; do not guess one.

Use those ports. Never assume 8081, 8000 or 3000: they belong to the main checkout.

`kitt who` says whether the repo runs one stack at a time (`single`) and which lane holds it. In the single mode there is one stack: run `kitt claim --wait 10m` before you drive the app, `kitt release` when you are done, and never `kitt up` another lane's app.

The env files in a lane are symlinks to the main checkout. Read them, do not edit them: an edit changes every lane.

### Which database a lane talks to

The linked env files decide, and they are the main checkout's: every lane shares them. `kitt status` prints, per env file, the database host and the project ref (never keys or passwords). Read that line before you run anything that writes (a migration, a seed, a test that cleans up) and say in your report which project it was. A repo that keeps a local database in a branch's own migrations needs the app and the API pointed at it again after every `kitt up`, because `kitt up` rewrites the lane's `env_out` file; check `kitt status` after it. Never put a database URL or a key into a command line, a commit or your report: the host and the ref are enough.

## Run the app

```bash
kitt up              # start this lane's dev servers on its ports
kitt up admin        # an app that is not started by default
kitt down            # stop them
```

`kitt up` leaves alone whatever already answers on its port. In the single mode it also takes the stack from the lane that had it, unless that lane is in the middle of a test.

An app with `own = "touched"` in kitt.toml (an API in a container) runs in a lane only when the lane changes its files. Every other lane talks to the main checkout's, which `kitt up` starts when it is down: `{port:api}` is then the main checkout's port. A lane that changes the API gets its own, on its own port.

## The phone: one device, like the emulator

The person tests on a real phone on the Wi-Fi. The dev client keeps one address (`[device] port`, default 8080), where kitt's relay listens and passes everything on to the lane that is on the phone.

```bash
kitt phone use      # send this lane to the phone: starts what it runs, the app reloads on it
kitt phone status   # which lane is on the phone, and whether the phone is connected
```

When you finish something the person should look at, say so and offer `kitt phone use` (or the `h` key in the dashboard). Do not send your lane to the phone on your own while it shows another: the person may be looking at it. After the person's feedback, keep working; Metro reloads the phone with your next save.

## A pull request in a lane of its own: kitt pr, kitt review

```bash
kitt pr 512                # PR 512's lane: its branch checked out and installed (its lane when it has one)
kitt review 512            # the same, then its servers up and the phone's code
kitt review 512 --check    # the same, then the checks
kitt review                # the lanes made for pull requests
```

A PR's lane is a lane like any other: a commit there goes to the PR when you push. A fork's PR is checked out detached and cannot be pushed to.

## Check before you report

```bash
kitt check           # the checks of every app this lane touched, then the repo's own (lint over the diff, coverage)
kitt check --all     # every app's checks
```

The checks are the repo's own (kitt.toml) and are meant to equal what CI runs, so a green `kitt check` means CI will not find these problems after the push. Besides each touched app's tests, lint and type-check, the repo's checks cover the whole diff against the base (`{base}` is `origin/<base branch>`: run `git fetch` first if the base moved). `kitt check` exits 1 when any check fails. Fix what fails; do not report done over a red check. A step CI only reports (diff coverage) is report-only here too: read its output, it does not fail the run.

## Hand a slice to an implementer: kitt fork

```bash
kitt fork <slice>            # in the lane: a sibling worktree <lane>-<slice>, branch <lane-branch>-<slice>, from the lane's tip, installed
kitt fork <slice> --apps api # only that app's setup (a Python venv is slow)
```

Use it when an implementer agent (not you) works on one slice and must commit. Do not start agents in a bare `git worktree` or `.claude/worktrees` checkout: they start on the base branch, not on the lane's tip, and a fresh worktree has no installed dependencies and no hook shims (`core.hooksPath` points at a folder the install writes), so git skips the hooks silently or a linked `node_modules` breaks them. A fork is installed like a lane, so a commit in it runs the repo's real hooks. `kitt fork` warns when the hooks folder is still missing.

Commits come back into the lane with `git merge <fork branch>` (or cherry-pick). Then `kitt rm <fork lane>` removes the worktree and the branch, without `--force`; it refuses while the fork holds commits the lane's branch lacks. Remove your forks when the slice is merged.

## Clean up merged lanes

```bash
kitt rm --merged --dry-run   # which lanes would go, and why the others stay
kitt rm --merged             # remove them
```

A lane goes when its PR is merged, its tip is on the remote and its tree is clean. A lane with unpushed commits, uncommitted files or an unmerged PR stays, with the reason printed. Never `kitt rm --force` a lane you did not create.

## Forbidden

- Never `--no-verify`, `HUSKY=0` or any other way around a repo's hooks. If a hook fails, fix what it reports; if it cannot run, say so and stop.
- Never `--force` past another lane's hold on the stack or the emulator.
- Never edit a linked env file (it is the main checkout's) or print its secrets.

## Prove a change that is visible in the app

The emulator is one device for all lanes: an Android emulator through adb, or on a Mac a booted iOS simulator. kitt picks whichever runs (Android first); `KITT_PLATFORM=ios` or `android` chooses.

Who may use it is a lease. `kitt focus` and `kitt up` leave a soft one: the next lane simply takes over. A proof or a claim holds a hard one: other lanes wait until it is released. `kitt proof begin` takes the hard lease (in the single mode the whole stack: it starts this lane's servers and stops the other lane's), loads this lane's app, and `kitt proof end` gives it back.

```bash
kitt proof begin                 # waits for the emulator, loads this lane's bundle, prints the repo's proof guide
# drive the app; begin prints how for the device it picked:
#   Android: adb shell input tap / swipe / text, uiautomator dump for coordinates
#   iOS: axe or idb when installed (tap, type, describe-ui); else deep links: xcrun simctl openurl <udid> <scheme>://<path>
kitt proof shot "recipe with one section"     # one shot per state worth showing; prints the file, read it to verify
kitt proof end --pass            # or: --fail --note "what is wrong"
```

- Begin only when the code is ready to be looked at; end as soon as you have the shots. Other lanes wait while you hold the emulator.
- `kitt proof begin` refuses a dev client that is missing or holds other native code than the lane (`kitt client` says which: current, stale, missing, unknown). Then run `kitt client build`: it builds the lane's native code in kitt's own short-path checkout and installs it (minutes the first time, seconds for a build it kept). Never build native code inside the lane (`expo run:android`, `just android`): on Windows the lane's long path breaks the native build, and the lane would carry an `android/` folder.
- If `kitt proof begin` or `kitt claim` fails after its wait, report "stack held by <lane>" and stop. Do not use `--force`: taking a stack from another agent's test is the person's decision.
- Look at each shot you take. A proof of a broken screen is a `--fail`, with a note that says what is wrong.
- For a web app, take the screenshots with the browser tool and add them: `kitt proof add shot.png "empty state"`, with `kitt proof begin --no-emulator`.
- Commits after a proof make it stale. Prove again after the last change.

Say in your report that the proof exists and what it shows; the person opens it from the dashboard.

## The proof sheet: show what changed

Loose shots are not a proof anyone reads. An issue's proof is one **sheet**: the shots in panels, the change drawn onto them and numbered, a verdict per acceptance criterion. One comment on the issue carries it and is edited with each new version.

```bash
kitt prove <journey> --no-post   # or proof begin / shot / end: the shots
kitt proof sheet init            # the issue's folder: shots copied in as v1-*, proof.json started
# read every shot, write proof.json, draw the marks
kitt proof sheet --grid          # the sheet with a pixel grid over each shot: check every mark against it
kitt proof sheet                 # the sheet itself; read the PNG
kitt proof sheet post            # the issue's one proof comment, posted or edited
```

1. **Read every shot** with the Read tool before writing anything. Do not judge from file names, logs or an exit code. For each visible acceptance criterion, name the shot that shows it and what is on screen: real data, the number or state it asks for, nothing cut off, no error state, no spinner left behind. A criterion with no shot is not proven.
2. **Pick the panels**, in the order the person meets the screens. `compare` for every change to an existing screen and for a bug (the same journey on the base and on the branch: `kitt fork` or a lane at the base, never a bare `git worktree`); `feature` for something new; `sequence` for a flow. Drop shots that show nothing.
3. **Draw what changed.** Marks are in the shot file's pixels (the Read tool says how it scaled the picture; multiply back). `kitt proof sheet marks <before> <after>` boxes what differs between two shots of one screen: keep, merge or drop its boxes, never paste them unread. Then:
   - `box` or `circle` around a changed element, `arrow` to point at a small one, `highlight` over a text or row, `path` to underline or trace an odd shape, `note` for a short label on the shot (`"44 pt target"`), `redact` over private data.
   - Number each mark (`n`) after its line in the panel's `changes` or `notes`, one line per change, written for the person using the app.
   - `tone: "danger"` for what is wrong on a fail or partial sheet, `"warning"` for what needs a look.
4. **Check the marks**: render with `--grid`, read it, move any mark that is off its target, then render without the grid and read that too. Every mark on its target, nothing cut off.
5. **Fill the rest**: `summary` (one or two sentences on what changed for the person), `subject` and `journey` when they matter, `before` for a compare (`"main <sha>"`), `checks` with one row per visible criterion: `proven`, `not proven` (say what the shot shows instead) or `not visible`.
6. **Post** with `kitt proof sheet post`. It uploads the sheet, posts or edits the one comment, and removes kitt's older proof comments.

**A new version after a fix**: prove again, then `kitt proof sheet init`. proof.json moves to the next version (history gets v1 and a line for this one, `after` and `verdict` are the new proof's) and the new shots arrive as `v2-*`. Write the history line's note (what changed since the last version), point the panels at the new shots (a `compare` of the old shot labelled `"Proof v1"` and the new one labelled `"Proof v2"` shows the fix), update `checks`, render, read, post. The same comment is edited.

A revised sheet keeps the layout and criterion names. Rewrite the cleared summary, results and notes after reading the new shots. Keep historical screenshots in `compare.before`; use imported current shots in `compare.after`, feature and sequence panels. For each visible check, set `evidence` to the exact `src` of a displayed current shot. `post` checks these references before updating the issue.

A sheet from a proof on a hosted database (`init --hosted`) shows real people's data and is never posted. Never run `kitt proof sheet prune` on your own: it deletes proof folders, and that is the person's call (or the repo's, with `[proof] prune`).
