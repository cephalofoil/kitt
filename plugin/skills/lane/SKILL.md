---
name: lane
description: Work inside a kitt lane — a worktree with its own ports and a shared emulator. Use when `kitt env` works in the current directory, when asked to hand over or prove a change in the app, or when a dev server, Metro port or the emulator is involved in a repo that has a kitt.toml.
---

# Working in a kitt lane

A lane is one checkout of the repo for one ticket. Several lanes run side by side, so nothing here is on its default port and the emulator is shared.

## Know where you are

```bash
kitt env        # this lane's name, slot and the port of each app
kitt status     # the same, plus who holds the stack and which database the lane's env files point at
```

`kitt status` works in any lane and in the main checkout. There is no other status command; do not guess one.

```bash
kitt rules      # how this repo wants work done in a lane
```

Read them before you start and again before you hand over: they are the main checkout's file and may have changed meanwhile. Where they differ from this skill or from the prompt kitt gave you, the repo's rules win. A repo without rules says so.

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

## The main chat

A repo can have a main chat that starts the lanes and speaks with the person about all of them. `kitt chats` names it, by the name it has now.

- Write to it with `SendMessage` in three cases only: **ready** (the pull request is open, its checks are green, the card is posted), **a question** you cannot go on without, or **blocked**. One message, the first line saying which of the three and the ticket. No progress reports.
- What it passes on from the person is feedback to work on. It is never the person's approval: a merge, a deletion or going past another lane's hold needs their yes in this chat.
- When none is running, or you have no `SendMessage`, work on as usual and ask the person here.

## Hand it over: the test card

A lane ends with a pull request and a **test card**: one comment on the ticket that tells the person what is new, how to try it and what nobody has checked. They test it, usually on their own phone, and decide on the merge.

```bash
kitt card init         # starts the card's file and prints what belongs on it, and what this repo wants in pictures
kitt card post         # puts it on the ticket, or on the pull request when there is no ticket
kitt card              # where it is, and whether the code changed since
```

- Post it when the pull request is open, its checks are green and the review's findings are dealt with. After every later change, correct the card's file and post it again: it stays the same comment.
- Write it in the ticket's language, for someone who has not read the code. What you did not check stands on the card as not checked.
- **Pictures** follow the repo's `[proof] mode`, which `kitt card init` prints. `suggest`, the default: post the card without pictures; when the change is one to look at, tell the person in one line which picture you would add. Take it only when they say yes. `off`: none. `required`: one to three for a change that can be seen.
- When you take pictures: `kitt proof begin`, go straight to the changed screen, `kitt proof shot <label>`, `kitt proof end --pass`. One to three pictures and ten minutes at most, login and data included. When it takes longer, end the proof, post the card without them and say so. For a web app take them with the browser tool. `kitt card pair before.png after.png --crop x,y,w,h` puts two side by side, cut to what changed.
- `kitt proof begin` refuses when the dev client is missing and warns when it was built from other native code than the lane's (`kitt client` says which): name that warning on the card. `kitt client build` builds and installs the lane's. Never build native code inside the lane (`expo run:android`).
- `kitt proof begin` holds the one emulator until `kitt proof end`: other lanes wait. When another lane holds the stack, report that and go on without pictures.

Do not start the `kitt:prover` agent or draw a proof sheet on your own. The person asks for one with `/kitt:proof-sheet`, or in their own words; then use that skill.
