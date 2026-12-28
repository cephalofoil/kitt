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
    "prs_without_lane": 4,                  // the rows of the "mine" section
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
  "columns": [{ "id": "ticket", "title": "ticket", "chars": 16 }],   // a title may be "": the state column has none
  // Every registered repo: its lanes, your pull requests without one, your open tickets
  // with neither; under it other people's open PRs (folded); last, your pull requests in
  // repos kitt does not know, and those that ask your review.
  "sections": [{
    "id": "repo:shop", "kind": "repo|repo-prs|mine", "title": "shop", "subtitle": "", "note": "10 other worktrees · t shows them",
    "meta": [{ "text": "3 lanes", "tone": "dim" }, { "text": "1 waiting for you", "tone": "bad" }],  // beside the title: toned parts are pills
    "tracker": "github|linear",             // where the repo's tickets are (repo sections)
    "parent": "repo:shop", "folded": true,  // a sub-section (a repo's PRs) and whether it starts folded
    "empty": "no lanes yet · n starts one", // said instead of rows when there are none
    "columns": null,                        // set when the section has columns of its own (repo-prs, mine, a repo that hides its tickets' status)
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
  "kind": "lane|main|worktree|pr|mine|ticket",
  "depth": 1,                               // left out when 0: under the row before it with a smaller depth, whose ticket is its ticket's parent
  "path": "/src/shop-lanes/412-checkout",   // the checkout's folder and its branch, on lane, main and worktree rows: a host's
  "branch": "feat/412-checkout",            //   own list (the herdr app's sidebar) finds its row by them
  "attention": true,                        // its status is on you (counted in waiting)
  "cells": { "<column id>": { "text": "...", "tone": "bad", "bold": true, "state": "blocked", "action": "issue" } },
  "marks": [{ "id": "up|partial|emulator|phone|lease|hosted", "glyph": "▲", "tone": "good", "label": "...", "text": "api, web" }],
  "menu": { "title": "412-checkout", "lines": ["..."], "kinds": ["claude", "codex"], "usual": "claude", "actions": [] },
  "actions": [ /* the row's direct keys: the same actions as in its menu */ ]
}
```

What is yours stands in the repo's own section, once: a pull request you opened or are assigned, or one for a ticket that is assigned to you or in a lane, or for a sub-issue of such a ticket (someone else's says `by ana` in `kin`); and an open Linear ticket assigned to you that has no lane and no such pull request, as a `ticket` row (`ticket:<repo>/<id>`) whose menu has the ways to start a lane. Its `status` comes from every pull request Linear links to it, in any repo: `open in api` or `draft in api` (one this section does not list) | `2 sub-issues open` | `merged · done?` or `sub-issues done · done?` (state `ready`: all of it is through and only the ticket is still open; the menu starts on opening it) | `merged so far` (the same, but something still blocks it or a sub-issue was canceled) | `PR closed, not merged` | `no pull request yet` (in progress) | `not started`; `no lane yet` when Linear did not answer. `pr` is the newest of the ones the status is about, `#22 +1` with others. Every sub-issue of such a ticket has a row under it, whoever has it: its lane, its pull request, or a `ticket` row, for a finished one too (`state` says done or canceled, `status` is empty, `title` is dim; at most six finished ones a ticket). A ticket you only created is not listed otherwise. A release tool's pull request (release-please, changesets) stays with the others, whoever's token opened it.

The other `ticket` row (`ticket:<section>/<id>`, the section's id) is a parent ticket that has no row in the section while two or more of its sub-issues do; it is no lane and no pull request, and the section's title does not count it. kitt decides the order: rows of one parent stand together, and a pull request comes after the one it is built on (its base is that one's branch).

The `kin` cell is there when the row has one thing to say of what it hangs together with, to draw beside the title: `state` blocked (open tickets block its ticket) | stack (`on #607`) | children (`2 of 5 sub-issues done`, `1 of 2 sub-issues done · 1 canceled`) | parent (`part of ENG-20`, when it is not nested under it) | person (`by ana`). A pull request that is ready but built on an open one has the status `ready after #607`, not `ready to merge`.

A menu may have a `graph` (Linear's parent, sub-issues and blocks; the stack in any repo), all of it for the menu to draw:

```jsonc
"graph": {
  "tree": [{ "id": "ENG-20", "title": "...", "depth": 0, "self": false, "state": { /* as the state cell */ }, "pr": "#30 #31", "action": "ticket:ENG-20" }],
  "more": 2,                                // sub-issues left out of a long tree
  "blocked_by": [], "blocks": [],           // nodes; a finished blocker stays in, its state says so
  "self": { "id": "ENG-22" },               // the row's own ticket, between the two
  "stack": [{ "id": "#30", "self": true }], // the order the pull requests merge in
  "prs": [{ "id": "#21", "state": { "state": "merged" } }], // every PR of the ticket, oldest first, when the row and the stack do not show them all
  "actions": []                             // what a node's action runs through kitt act; not buttons of the menu
}
```

A cell with an `action` is a link: a click runs the row's action of that id (the ticket, the pull request, the proof). kitt picks it by the repo's tracker, so a UI never works out where a link goes; the action's `detail` or `label` says it.

Cell states, for a UI that draws more than text: `mark` blocked|working|done|idle|none|pr; `icon` issue|linear|main|review|pr|lane|worktree (its text names it, for a tooltip); `ticket` github|linear|lane (no pull request, or the tracker has not answered: the lane's name)|none (a pull request without a ticket: `no ticket`, its action `set-ticket`; empty on a pull request's row while the tracker has not answered); `state` (the ticket's status in its tracker: Linear's state name, or GitHub's open / in progress / in review / done / not planned) backlog|todo|progress|review|done|canceled|none, left out of a repo with `[tracker] status = false`; `agent` the same as mark; `git` dirty|behind; `pr` ("#77 conflicts": the number, then the word) open|pass|approved|changes|conflicts|fail|running|merged|closed|draft|none; `proof` pass|fail|stale|running|sheet (a proof sheet and no run)|installing|missing|checks-pass|checks-fail(-stale)|none; `status` me (on you: coloured, counted) | ready (your next step, nothing wrong) | merged | closed | wait (on someone or something else); `role` author|assigned|review; `ref` kitt|github (whether kitt knows the repo).

A `pr` cell also has `health`, `{ "text": "checks fail", "tone": "bad" }`: how the pull request itself stands, whatever its lane's agent or proof does. It is what a UI colours a pull request by, `text` the reason for a tooltip. In this order: `merged` (magenta) | `closed` (dim) | `conflicts` (bad) | `checks fail` (bad) | `changes requested` (warn) | `checks running` (warn) | `draft` (dim) | `approved`, `waiting for ana`, `needs a review`, `checks pass`, `open` (all good: nothing is wrong and nothing runs). A draft with one of the problems or running checks says both: `draft · checks fail`. Of each check only the newest run counts, as in `gh pr checks`. It is left out where kitt has not read the pull request from GitHub (`ticket` rows, a number alone); show the number without a colour then.

The status column is the agent (`agent`), what the row waits for (`status`) and the git counts (`git`), drawn together. kitt decides the order: an agent that asks or is done, a merged or closed PR, conflicts, failing checks, requested changes, a failed proof, then draft (a draft with one of the problems before it says both: "draft · checks fail"), running checks, approval, reviewers, and before a PR: commits, changes, not started.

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

The actions that open something: `issue` (the ticket, in either tracker), `github` (the pull request on GitHub), `linear-pr` (the pull request in Linear, only in a Linear repo; `github` then has no key), `proof` (the newest proof sheet, its page when there is one, else the last run's page), `proof-run` (the run's page, when there is a sheet too), `browser` (the web app). `set-ticket` asks for a ticket (`ask`) and gives it to the lane or, in a Linear repo, links the pull request to it.

A `status` cell also has `on`, whose turn it is: `you` (answer, test, merge, close) | `lane` (fix, finish) | `ci` | `others` (a reviewer, another pull request, sub-issues). It is left out when it is nobody's: merged, closed, not started. `on` and `state` differ on purpose: failing checks of your own pull request are coloured as yours (`me`), and the lane's to fix. `kitt overview` prints the view by it.

Tones: `fg dim muted accent good warn bad cyan magenta`. A UI maps them to its theme.

## Acting: `kitt act`

```
kitt act --action <id> [--row <row id>] [--input <text>] [--repo <name>] [--prompt <text>] [--ticket] [--force]
```

prints one JSON line `{"v":1, "ok", "message", "tone", "data"}` and exits 1 when not ok. A row's action is looked up by id in the view the UI showed (or a fresh one, for a row made a moment ago); kitt runs it as its own process, says what runs in the view's `status` while it does, and leaves the result there for a minute.

- `refresh`, `all` (show or hide the worktrees that are no lane): no row.
- `backlog --repo r` → `data: {kind: "backlog", repo, state, pattern, issues: [{arg, label, title, body, url, labels, updated, ticket, state, lane}]}`; `lane` is the row id of the issue's lane when it has one. The data's `state` is the tracker's state the list is of (Linear's `ready`), "" for all open issues; `pattern` is the shape of a ticket the list may lack, "" in a GitHub repo.
- `backlog --repo r --input ENG-123` → the same data with that one issue, whatever its state.
- `new --input x --repo r [--ticket]` → `data: {kind: "menu", input, repo, menu}`: how a lane for x can be opened; then `new:<i>` or `new:<i>:<kind>` with the same input and repo starts it.
- A row's action by its id. Answers with data:
  - `{kind: "force", reason}` when `remove` refuses (unsaved work); the same action with `--force` removes it anyway;
  - `{kind: "phone", lane, link, address, connected, notes, qr}` after `phone`: `qr` is the code as rows of `0`/`1`.
  - `restore` (key `w`, on every lane row) reopens the row's repo in herdr: its own workspace, and under it the lanes that were open. No data.

## A lane: `kitt status --json`

For a UI beside the lane's agent (pr-watch), run in the lane's folder or with its name. The ticket is asked of the repo's tracker and kept on disk for two minutes, so it can be asked often; it exits 1 outside a registered repo.

```jsonc
{
  "v": 1, "repo": "app", "lane": "eng-14-logout",
  "tracker": "github|linear",               // where the repo's pull requests open
  "pulls": "https://linear.review/o/app/pull/",   // a pull request's number behind it is its page there; "" when unknown
  "pulls_draft": false,                     // a new pull request is opened as a draft ([ship] draft)
  "ticket": {                               // or null: the lane's own, else its pull request's
    "id": "ENG-14", "on": "github|linear",
    "title": "Logout",                      // title, state and kind are "" while the tracker has not answered
    "state": "in review", "kind": "backlog|todo|progress|review|done|canceled",
    "url": "https://linear.app/…"           // its page, "" while kitt does not know it
  },
  "proof": {                                // or null: neither a run nor a sheet
    "status": "pass|fail|running",          // the last run's; "" when there is only a sheet
    "stale": false,                         // the code changed since the run
    "shots": 3,
    "sheet": 2, "sheet_old": true           // the newest proof sheet's version (0: none); a proof ran after it was drawn
  }
}
```

`kitt open --ticket`, `kitt open --pr <n>` and `kitt proof open` open them, and print what they opened.

## The checks: `kitt check --json`

The JSON is all of stdout; progress and setup output go to stderr. The exit status is 0 exactly when `ok` is true. A wrong option or an unknown lane exits 1 with no JSON.

```jsonc
{
  "v": 1, "ok": true,
  "strict": true,                           // only a strict report can be verified
  "run_id": "portions-a01",                 // --run-id, or one kitt made up
  "repo": "app", "lane": "eng-14-logout",
  "app": "web",                             // --app; left out without it
  "all": true,                              // --all
  "base": "<sha>",                          // strict: the commit whose kitt.toml said what is required
  "commit": "<sha>", "tree": "<sha>",       // what the run started on
  "started": "…", "finished": "…",
  "checks": [{
    "app": "web",                           // "repo" for the repo's own checks
    "name": "bun run lint",                 // the line as kitt.toml has it
    "command": "bun run lint",              // the line that ran; {db:KEY} stays as written
    "status": "passed|failed|not_run", "ms": 1840,
    "error": "…"                            // a failed line's last 30 lines, without colours, logins in URLs and secrets from kitt's environment or database
  }],
  "setup": [{"app": "web", "status": "ok|failed|not_run"}],   // not_run: not kitt's to run here (the main checkout, a shared app, none)
  "problems": ["…"]                         // strict: everything that kept it from passing
}
```

`kitt check --verify <file> --json` → `{v, ok, run_id, base, commit, tree, problems}`: whether that report holds for the lane as it is now. In Go it is `verifyReport`.

## The chats: `kitt chats --json`

`{"v": 1, "repo": "shop", "chats": [{"lane": "412-checkout", "main": false, "name": "Checkout in one step", "status": "busy", "self": false}]}`: the running Claude Code chats that belong to the repo's lanes, the main chat first (`main` true, `lane` empty). `name` is what the chat is called now, the address a message goes to; `self` marks the chat that asked. A lane without a running chat is not listed, one with two is listed twice.

## An issue: `kitt issue --json`

`kitt issue [issue|lane] [--repo r] --json` → `{v, id, on (github|linear), title, state, url, labels, description, comments: [{author, created, body, proof}]}`, newest comment last. `proof` marks a comment kitt posted for the change: a test card, a proof sheet or a proof's shots.

## Settings: `kitt config`

- `kitt config get [--repo r]` → `{v, ok, kitt: {home, herdr, using, repos, mod}, repo: {name, root, path, source, etag, sections, schema, values, effective, apps, issues, counts, secrets}}`. `schema` lists every key a UI may edit: `{key, type (string|text|int|bool|string[]|int[]|enum), choices, section, label, help, example, default}`; `values` is what the file says, `effective` what kitt uses.
- `kitt config set --repo r --etag e --ops '[{"op":"set","key":"base","value":"main"},{"op":"unset","key":"lanes"}]'` edits `kitt.toml` as text (comments and order stay, a `.bak` is kept) and answers `{v, ok, message, changed, etag, issues, stale}`; `stale: true` when the file changed since `e`. The ops `herdr` (`value`: app|tui|auto), `repo.add` (`path`) and `repo.remove` (`name`) change kitt's own settings.
- `kitt config test [--repo r]` → `{v, ok, checks: [{section, id, ok, severity, detail, fix}]}`.
