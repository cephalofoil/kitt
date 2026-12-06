# The contract between kitt and its UIs

kitt decides; a UI shows what kitt says and sends back the ids kitt gave it (docs/principles.md 1–3). This page is what a UI may rely on. It is version 1: fields are only added; a rename or a removal comes with version 2, and kitt serves both for a while.

`cmd/kitt/testdata/view.golden.json` pins the view's shape (`go test -run TestViewContract`; `-update` after a deliberate change, noted here). `herdr-app/tests` reads the same file, so the herdr app's mod tests against what kitt really writes.

## The view: `kitt view`, `kitt serve`

`kitt view` prints the view model once. `kitt serve` keeps it in `<kitt home>/ui/view.json` (kitt home: `KITT_HOME`, else the OS config folder's `kitt`):

- written atomically (a temp file `.view.json.*`, then a rename), and only when it changed; an unchanged view is written again every 20 s, so `generated_at` older than a minute means kitt serve stopped;
- `kitt serve --detach` starts one in the background unless one runs; `--status` prints `{running, pid, view, dir, generated_at}`; `--stop` ends it.

```jsonc
{
  "v": 1,
  "generated_at": "2026-12-06T00:23:00Z",   // RFC 3339, UTC
  "ready": true,                            // false: kitt has not read the lanes yet
  "refreshing": false,                      // a refresh asked for is running
  "header": {
    "lanes": 6,
    "needs_me": 1,                          // lanes whose agent waits for you (the toast counts these)
    "waiting": 4,                           // every row whose status is on you
    "prs_without_lane": 4,                  // your pull requests no lane holds (the "mine" section)
    "emulator": "486-collection",           // the lane the emulator shows, or ""
    "stack": { "lane": "...", "reason": "..." },     // or null: the lane holding the shared stack
    "phone": { "state": "connected|not-connected|...", "lane": "...", "text": "...", "tone": "good" },  // or null
    "hidden": 10, "showing_all": false,     // worktrees that are no lane, and whether they are shown
    "interval_seconds": 3,
    "sources": [{ "name": "github", "ok": true, "stale": false, "at": "" }],
    "repos": ["shop"]
  },
  "status": { "text": "… up · 412-checkout", "tone": "warn" },   // "… " first: something runs now
  // A lane section's columns: icon, ticket (a link; the lane's name without one), state (the ticket's status), pr, status, title, proof, marks (icons).
  "columns": [{ "id": "ticket", "title": "issue", "chars": 9 }],
  // Every registered repo, with lanes or without; under each the repo's open PRs
  // no lane holds (folded); last, your pull requests across GitHub.
  "sections": [{
    "id": "repo:shop", "kind": "repo|repo-prs|mine", "title": "shop", "subtitle": "", "note": "10 other worktrees · t shows them",
    "meta": [{ "text": "3 lanes", "tone": "dim" }, { "text": "1 waiting for you", "tone": "bad" }],  // beside the title: toned parts are pills
    "tracker": "github|linear",             // where the repo's tickets are (repo sections)
    "parent": "repo:shop", "folded": true,  // a sub-section (a repo's PRs) and whether it starts folded
    "empty": "no lanes yet · n starts one", // said instead of rows when there are none
    "columns": null,                        // set when the section has columns of its own (repo-prs, mine, a Linear repo)
    "rows": [ /* rows, below */ ]
  }],
  "legend": [{ "key": "enter", "label": "menu" }],
  "marks": [{ "glyph": "▲", "tone": "good", "label": "dev servers up" }],
  "new_lane": { "repos": ["shop"], "repo": "shop", "key_pattern": "^...$", "hint": "..." },
  "board": [ /* actions of the whole board: refresh r, new n, backlog b, all t */ ]
}
```

A row:

```jsonc
{
  "id": "lane:shop/412-checkout",          // lane:<repo>/<name> | worktree:<repo>/<name> | pr:<repo>#<n> | mine:<owner/name>#<n>
  "kind": "lane|main|worktree|pr|mine",
  "attention": true,                        // its status is on you (counted in waiting)
  "cells": { "<column id>": { "text": "...", "tone": "bad", "bold": true, "state": "blocked" } },
  "marks": [{ "id": "up|partial|emulator|phone|lease|hosted", "glyph": "▲", "tone": "good", "label": "...", "text": "api, web" }],
  "menu": { "title": "412-checkout", "lines": ["..."], "kinds": ["claude", "codex"], "usual": "claude", "actions": [] },
  "actions": [ /* the row's direct keys: the same actions as in its menu */ ]
}
```

Cell states, for a UI that draws more than text: `mark` blocked|working|done|idle|none|pr; `icon` issue|linear|main|review|pr|lane|worktree (its text names it, for a tooltip); `ticket` github|linear|pr|lane (no ticket: the lane's name); `state` (the ticket's status in its tracker: Linear's state name, or GitHub's open / in progress / in review / done / not planned) backlog|todo|progress|review|done|canceled|none, left out of a repo with `[tracker] status = false`; `agent` the same as mark; `git` dirty|behind; `pr` ("#77 conflicts": the number, then the word) open|pass|approved|changes|conflicts|fail|running|merged|closed|draft|none; `proof` pass|fail|stale|running|installing|missing|checks-pass|checks-fail(-stale)|none; `status` me (on you: coloured, counted) | ready (your next step, nothing wrong) | merged | closed | wait (on someone or something else); `role` author|assigned|review; `ref` kitt|github (whether kitt knows the repo).

The status column is the agent (`agent`), what the row waits for (`status`) and the git counts (`git`), drawn together. kitt decides the order: an agent that asks or is done, a merged or closed PR, conflicts, failing checks, requested changes, a failed proof, then draft, running checks, approval, reviewers, and before a PR: commits, changes, not started.

An action:

```jsonc
{
  "id": "remove",            // what `kitt act --action` takes
  "key": "x", "label": "remove", "detail": "remove the worktree, its servers and its state",
  "group": "open",           // "open": one of the ways to open the lane (the menu's first part)
  "kind": "codex",           // an opening for that agent kind (the menu shows one kind at a time)
  "default": true,           // the menu's cursor starts here
  "enabled": true, "why": "", // disabled: why, to show instead of running it
  "confirm": "remove 412-checkout?", "danger": true,   // ask first; danger: say it in red
  "ask": "what is the agent to do?"                    // a prompt to type first, sent as --prompt
}
```

Tones: `fg dim muted accent good warn bad cyan magenta`. A UI maps them to its theme.

## Acting: `kitt act`

```
kitt act --action <id> [--row <row id>] [--input <text>] [--repo <name>] [--prompt <text>] [--ticket] [--force]
```

prints one JSON line `{"v":1, "ok", "message", "tone", "data"}` and exits 1 when not ok. A row's action is looked up by id in the view the UI showed (or a fresh one, for a row made a moment ago); kitt runs it as its own process, says what runs in the view's `status` while it does, and leaves the result there for a minute.

- `refresh`, `all` (show or hide the worktrees that are no lane): no row.
- `backlog --repo r` → `data: {kind: "backlog", repo, issues: [{arg, label, title, body, url, labels, updated, ticket, lane}]}`; `lane` is the row id of the issue's lane when it has one.
- `new --input x --repo r [--ticket]` → `data: {kind: "menu", input, repo, menu}`: how a lane for x can be opened; then `new:<i>` or `new:<i>:<kind>` with the same input and repo starts it.
- A row's action by its id. Answers with data:
  - `{kind: "force", reason}` when `remove` refuses (unsaved work); the same action with `--force` removes it anyway;
  - `{kind: "phone", lane, link, address, connected, notes, qr}` after `phone`: `qr` is the code as rows of `0`/`1`.
  - `restore` (key `w`, on every lane row) reopens the row's repo in herdr: its own workspace, and under it the lanes that were open. No data.

## Settings: `kitt config`

- `kitt config get [--repo r]` → `{v, ok, kitt: {home, herdr, using, repos, mod}, repo: {name, root, path, source, etag, sections, schema, values, effective, apps, issues, counts, secrets}}`. `schema` lists every key a UI may edit: `{key, type (string|text|int|bool|string[]|int[]|enum), choices, section, label, help, example, default}`; `values` is what the file says, `effective` what kitt uses.
- `kitt config set --repo r --etag e --ops '[{"op":"set","key":"base","value":"main"},{"op":"unset","key":"lanes"}]'` edits `kitt.toml` as text (comments and order stay, a `.bak` is kept) and answers `{v, ok, message, changed, etag, issues, stale}`; `stale: true` when the file changed since `e`. The ops `herdr` (`value`: app|tui|auto), `repo.add` (`path`) and `repo.remove` (`name`) change kitt's own settings.
- `kitt config test [--repo r]` → `{v, ok, checks: [{section, id, ok, severity, detail, fix}]}`.
