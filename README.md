# kitt

<img width="2172" height="724" alt="Kitt-Logo mit kobaltblauen Ts" src="https://github.com/user-attachments/assets/0bbde4f9-62bc-4e15-ac01-c3796f27b836" />


Parallel work on a repo as **lanes**: one worktree per ticket, each with its own ports, its own agent in [herdr](https://herdr.dev), and at the end a test card that tells you what to try before you merge.

Two parts:

- `kitt`, a Go CLI: lanes, dev servers, the emulator, checks, proofs, and a dashboard.
- `kitt`, a Claude Code plugin from the `wikon` marketplace, everything kitt brings to the agent in one install:
  - the `lane` skill tells an agent how to work in a lane;
  - `/kitt:setup` sets a repo up: it reads the repo, asks you what the files do not say, writes `kitt.toml` and tries it ([kitt.toml](#kitttoml));
  - `/kitt:main` makes a chat the main one: it starts the lanes and leads them with you ([The main chat](#the-main-chat));
  - `/kitt:factory-setup` sets up cloud runs: `kitt cloud KITT-42`, and a Claude cloud session builds the ticket to a pull request ([Tickets in the cloud](#tickets-in-the-cloud)), and `/kitt:factory-setup linear` the button in Linear that starts one;
  - `/kitt:proof-sheet` draws a full proof sheet when you ask for one and hands it to you as a page (its `prover` agent takes the shots on Sonnet);
  - [pr-watch](#pr-watch): PR checks, uncommitted work and rebase state above the prompt.

## Install

```
go build -o ~/.local/bin/kitt ./cmd/kitt     # any directory on PATH; on Windows see below

/plugin marketplace add cephalofoil/kitt
/plugin install kitt@wikon
```

Coming from the separate `pr-watch@kitt` and `lanes@kitt`: remove both and the old marketplace first (`/plugin marketplace remove kitt`), then add it again as above. The skill is now `kitt:lane`, the agent `kitt:prover`, and pr-watch's tools are `mcp__kitt__*`.

`kitt doctor` says what is missing (git, gh, herdr or herdr-app and hc, adb or the iOS simulator, symlinks), which herdr kitt uses and which device.

### On Windows

In PowerShell, from the repo root (`~` is not expanded for `go build`, so use `$HOME`):

```powershell
New-Item -ItemType Directory -Force "$HOME\.local\bin" | Out-Null
go build -o "$HOME\.local\bin\kitt.exe" ./cmd/kitt
```

Once, put that folder on your user PATH, then open a new terminal:

```powershell
$bin  = "$HOME\.local\bin"
$path = [Environment]::GetEnvironmentVariable("Path", "User")
if (($path -split ';') -notcontains $bin) {
  [Environment]::SetEnvironmentVariable("Path", "$path;$bin", "User")
}
```

To update, run the `go build` line again. `kitt doctor` checks symlinks: turn on Developer Mode (Settings → System → For developers) so env files are symlinked into lanes; without it kitt falls back to hard links.

## A day with it

The first time in a repo, type `/kitt:setup` in Claude Code there: it registers the repo and writes its `kitt.toml` with you. By hand it is the first two lines:

```
kitt repo add                 # once, inside the repo: registers it and shows what kitt detects
kitt init                     # optional: write that as kitt.toml to edit (--home for a repo that is not yours)
kitt dash --workspace         # the dashboard as its own herdr workspace

kitt new 338                  # lane for issue 338: worktree, branch, env links, install, and an agent started on the issue
kitt new 412 --apps web       # a lane about the website: starts the web app, leaves the emulator alone
kitt new settings-proto --prompt "/wayfinder settings across several screens"
kitt new tryout --blank --up  # no ticket: a lane, a blank agent to talk to, its dev servers running
kitt cloud ENG-42             # let the cloud build a ticket: prints the session's link (Tickets in the cloud, below)
kitt issue 338                # read an issue from the repo's tracker, GitHub or Linear; in a lane, kitt issue reads its own
```

The agent opens as soon as the worktree is there; the install runs after it, and a prompt waits for the install.

An agent put on an issue is told where it ends: the change built and checked, a pull request that closes the issue, and a [test card](#the-test-card) on the ticket. It starts without asking first, names what it decided on the card, and does not merge. `[agent] prompt` in `kitt.toml` replaces that text; `{issue}`, `{title}` and `{url}` are filled in.

**Rules of the repo.** How work is done in a repo ("the checks run in CI, not here") goes into one file, which `kitt.toml` names:

```toml
[agent]
rules = "docs/lane-rules.md"
```

It adds to what kitt tells the agent and does not replace it; where the two differ, the repo's rules win. What is to be done stays in the ticket. Every lane's agent is pointed to it, whether the lane is for an issue, a Linear ticket or a pull request, and reads it with `kitt rules`. An agent started without a prompt hears of it from the kitt plugin, in Claude Code and in opencode. The file is always the main checkout's: change it there once and the lanes already at work read the new text, and a pull request cannot bring rules of its own. When the file is missing, kitt says so when it makes a lane for a pull request or starts an agent, and in the settings.

The agent is Claude Code unless `[agent] kind` in `kitt.toml` says otherwise. `--with claude|opencode` on `kitt new`, `focus` and `agent` picks one for a lane, and the lane keeps it. In the dashboards' open dialog, tab switches between them. See [opencode](#opencode).

In the dashboard, one row per lane: the apps it has changed files of, the agent's state, uncommitted and behind counts, the PR and its checks, the last proof, which dev servers answer, and which lane the emulator shows.

| Key | |
|---|---|
| `enter` | go into the lane, after a dialog that offers what fits its state: go to it as it is (first, when it is open), a blank Claude or one more beside the one at work, its dev servers started or restarted with its app in the emulator, Claude put on the issue or told what you type |
| `g` | start the lane's agent (on its issue, if it has one) |
| `e` | only point the emulator at the lane |
| `h` | send the lane to the phone on the Wi-Fi: one address the dev client keeps, the app reloads on the lane (the header says whether the phone is connected, `◆` marks its lane) |
| `o` | open the lane's web app in the browser |
| `i` | install what the lane runs, when a lane shows `no install` (installs run one lane at a time) |
| `u` / `d` | start / stop the lane's dev servers |
| `c` | run the repo's checks for the apps the lane touched |
| `l` / `L` | open the lane's issue or ticket / its pull request, where the repo's [tracker](#trackers) is |
| `p` | open the lane's proof: the newest proof sheet of its ticket, else the last run's page |
| `n` | new lane: an issue number or a name, then a dialog for how it opens: a blank Claude, a blank Claude with the dev servers, or Claude prompted (with the issue, or what you type) with the dev servers |
| `b` | the backlog: the repo's open issues, the one under the cursor to read beside them (`space` reads on, `/` filters by words, a label or a number, `tab` goes to the next repo). `enter` on one makes its lane, after the same dialog: a blank Claude, or Claude put on the issue through to a pull request. An issue that has a lane already is gone into |
| `a` | adopt a worktree kitt did not create (Claude's, herdr's, a hand-made one) |
| `x` | remove a lane that holds nothing unsaved |
| `t` | show the worktrees that are not lanes |
| `w` | open the repo in herdr again as it was: its own workspace, and under it the lanes that were open. herdr closes a repo's lanes with the repo's workspace (closing its last tab is enough); kitt remembers which were open. The same from the shell: `kitt restore [repo]`, `--all` opens every lane. The herdr app keeps the lanes when the repo's space closes; the dashboard then opens the repo's space again by itself, and they sit under it again |

Under the lanes, the open pull requests that have no lane yet (a bot's are left out). `enter` on one opens it in a lane of its own (its branch, about the apps it touches), `v` does that with its servers up; `o` opens it on GitHub, or in Linear when the repo's tracker is Linear. The same from the shell: `kitt pr 380`.

Every key is also a command: `kitt focus`, `kitt agent`, `kitt backlog`, `kitt issue`, `kitt emu`, `kitt phone`, `kitt up`, `kitt check`, `kitt open`, `kitt proof open`, `kitt adopt`, `kitt rm`. See `kitt help`.

### The header

The dashboard opens with the kitt wordmark and, beside it, three facts: how many lanes there are, whether an agent is waiting for you, and which lane the emulator shows. Below 40 columns the wordmark gives way to the plain name.

`KITT_LOGO` picks another mark; `kitt logo` prints them all:

| Value | |
|---|---|
| not set | the wordmark, four lines |
| `lockup` | the tube beside a narrower wordmark, four lines |
| `small` | tube and wordmark in three lines |
| `tube`, `bead` | the tube alone, without or with a bead of putty |
| `medium`, `large`, `blocks` | other sizes; `blocks` draws the tube with half blocks only |
| `text` | no logo |

The tube is drawn with Unicode sextants (U+1FB00 and up). A font without them shows boxes there; the wordmark uses only block elements and draws everywhere.

## The main chat

One chat can lead the lanes with you. Open Claude Code in the repo's main checkout and type `/kitt:main`, with the tickets to start if you like.

| Who | does what |
|---|---|
| the main chat | starts lanes for the tickets and pull requests you name, bundles the lanes' questions, passes your feedback to the right lane, sets a ticket to done after the merge when its pull request does all of it. It writes no product code |
| a lane's chat | builds one ticket and brings its pull request to the merge. You can write to it directly at any time |
| kitt | knows where everything stands (`kitt overview`) and which chat is which (`kitt chats`) |
| you | test and merge |

The order is the ticket, and how work is done is `kitt rules`: there are no order files. The chats write to each other with Claude Code's own messages, and kitt gives them the names. A lane writes only when it is ready, has a question or is blocked. A message from a chat never counts as your approval. Without a main chat a lane works on as usual and asks you in its own chat.

A new chat can take over at any time: `/kitt:main` there, and it starts from `kitt overview`. A lane run by opencode has no messages to other chats: it asks you in its own.

## Trackers

Issues live in GitHub by default: `kitt new 412` and `kitt backlog` read them through `gh`, as ever. A repo whose issues are in Linear says so in `kitt.toml`:

```toml
[tracker]
kind = "linear"        # "github" (default) | "linear"
team = "ENG"           # Linear's team key
ready = "Todo"         # the state `kitt backlog` lists (default "Todo")
started = "In Progress"  # the state `kitt new` moves an issue to (default "In Progress")
```

An unknown key, an unknown kind or a Linear tracker without `team` is an error that names the problem.

**The token.** `LINEAR_API_KEY` in the environment, else a file in kitt's own folder (`linear-key`, mode 0600) that `kitt tracker login` writes from a key you type without echo (or pipe in). Never `kitt.toml` or any file of the repo. `kitt tracker` says which tracker the repo uses and where the token comes from, never the token; a missing token's error says how to set it, and kitt scrubs the key from everything it prints.

**`kitt new ENG-123`** looks the issue up, makes the lane on its Linear branch name (`--branch` wins), names the lane by the ticket, starts the agent on a brief built from the issue's title, URL and description, and moves the issue to `started`. A move Linear refuses is a warning; the lane stays. With `--no-agent` it still uses the branch name and moves the state. `[agent] prompt` is the brief's template: `{ticket}` (also `{issue}`), `{title}`, `{url}` and `{description}` are filled. The brief is kept on the lane, so `kitt agent` can hand it over again.

**`kitt backlog`** lists the team's issues in `ready`: ticket, title, labels, URL, and the lane each has. `--json` keeps its keys, with the ticket in `ticket` (and `number` 0). The dashboard's `b` and the herdr app's backlog show the same issues and start a lane on one. An issue in another state is not in the list: type its whole key (`ENG-123`) as the filter, and it is looked up and shown with its state.

**`kitt issue ENG-123`** prints one issue from the repo's tracker, GitHub or Linear: title, state, labels, URL, description and the comments, newest last. A test card or proof kitt posted is marked as one. A lane's name stands for its issue, and no name for the lane you are in; `--json` gives the same as data. The plugin's `prover` agent checks its handover against the issue with it.

**Where links open.** Every link to a ticket or a pull request follows the tracker, in `kitt dash`, the herdr app, pr-watch and the shell:

| | GitHub repo | Linear repo |
|---|---|---|
| `kitt open --ticket [lane]` | the issue on GitHub | the ticket in Linear |
| `kitt open --pr 380` | the pull request on GitHub | its review page in Linear; `--github` opens it on GitHub |

Linear's links open in its desktop app when the machine has it, else in the browser. Opening a pull request needs no API key; a ticket does only when kitt has not kept its address. A lane made from a pull request has no ticket of its own: in a Linear repo kitt reads it from the branch name (`tom/eng-12-login` is ENG-12), to show, read and open it. Nothing is posted to a ticket found that way.

**A pull request's ticket.** The ticket comes first and the pull request last, everywhere: in both dashboards (with the ticket's status), on pull requests without a lane, and in pr-watch. Which ticket it is follows the repo's tracker. In a Linear repo kitt asks Linear which ticket the pull request is linked to: by the branch, by `Fixes ENG-12` in the pull request, or by hand; that needs the API key. In a GitHub repo it is the issue the pull request closes. A ticket the text only mentions does not count, and of several the one the pull request closes is shown. A lane made from a ticket keeps that one; a pull request the tracker has no ticket for says `no ticket`. An answer is kept for two minutes. `kitt status --json` and `kitt issue` in the lane know the same ticket, but kitt posts proofs only to a lane's own.

**The same as text.** `kitt overview` prints where everything stands, a line for each lane, pull request and open ticket, sorted by whose turn it is: yours, the lane's, CI's, someone else's. What does not fit together comes first (merged, but the ticket is still open). It is the dashboard's own data and changes nothing, so an agent that is new to the repo can start from it alone.

```bash
kitt overview            # the repo you are in; outside one, every repo
kitt overview --all      # every repo, and your pull requests elsewhere
kitt overview --fresh    # read GitHub and the tracker again first
```

**What is yours.** On the board in the herdr app (`kitt view`) a repo's own list holds everything that is yours: its lanes, the pull requests you opened or are assigned, and the open Linear tickets assigned to you, also without a lane (`enter` starts one). Such a ticket says where it is: `not started`, `no pull request yet`, or `merged · done?` when its pull requests are all merged and only the ticket is still open (Linear closes a ticket by itself for a pull request that closes it, not for one that only contributes). Someone else's pull request is there when it is for a ticket of yours or a sub-issue of one. The sub-issues of your tickets stand under them, the done and canceled ones too. The arrow beside the ticket (or `←` and `→`) folds them away; folded it says how many there are, in red when one of them waits for you. A ticket you only wrote stays in the backlog. Other people's pull requests, and those a release tool opens with your token, are folded under it. The terminal dashboard lists lanes and open pull requests, without the tickets.

**What belongs together.** In a Linear repo the board nests sub-issues under their parent; a parent without a row of its own gets a line when two or more of its sub-issues are there. An open ticket that blocks a row's ticket is said beside the title (`blocked by ENG-9`). A pull request built on another one comes after it and says `ready after #607` instead of `ready to merge`, in every repo. `enter` on a row draws the rest above its actions: the parent with all its sub-issues, what blocks the ticket and what it blocks, and the merge order; a click opens a ticket or a pull request. GitHub's sub-issues are not read yet.

**`kitt ticket ENG-42`** gives the lane you are in its ticket afterwards (in the herdr app: click `no ticket`). It is then the lane's own, as if the lane was made from it, and in a Linear repo the lane's pull request is linked to it. Merging the pull request leaves the ticket open unless you pass `--closes`. `kitt ticket ENG-42 --pr 565` links a pull request without a lane, and `kitt ticket` alone says which ticket the lane has. On GitHub the link is written in the pull request (`Closes #12`); kitt says so and leaves the text to you.

`kitt-linear` (below) is Linear's own button: it hands the issue to `kitt new` with Linear's branch name and prompt, and needs no token. The tracker is kitt asking Linear itself, from the terminal or the dashboard, and moving the issue as well.

## From Linear

Linear's **Work on issue → Custom script** hands an issue to kitt. It can start a lane on your machine (macOS), or a run in the cloud (Windows and macOS). Linear has one custom script for issues, so it is one or the other.

### A lane

A lane on Linear's branch name, an agent started on Linear's prompt, the lane's workspace shown in herdr. Opened a second time, the issue goes back to its lane; a branch that exists only on origin is checked out, not started anew.

```
ln -s "$PWD/linear/kitt-linear" ~/.local/bin/kitt-linear
```

Turn on **Custom script** in Linear (Settings → Code & reviews → Configure coding tools), then `~/.linear/coding-tools.json`:

```json
{
  "openIssue": {
    "path": "/Users/<you>/.local/bin/kitt-linear",
    "args": ["{{issue.identifier}}", "--branch", "{{issue.branchName}}", "--dir", "{{workDir}}"],
    "env": ["LINEAR_PROMPT"]
  }
}
```

The prompt comes through the environment, not the arguments, so no text of it is read as a flag. `--dir` picks the registered repo the working directory lies in. Linear runs the script outside any shell and does not wait: it sets its own PATH, works in the background into `~/Library/Logs/kitt-linear.log`, starts herdr in Terminal when no herdr server runs (`KITT_TERMINAL=iTerm` for iTerm), and reports a failure as a notification.

`kitt-linear` runs on macOS only: it is a zsh script that uses `osascript` and `~/Library/Logs`. There is no Windows counterpart yet.

Linear's prompt is kept in plain text in kitt's `state.json`, like any `--prompt` given to `kitt new`, so `g` can start the agent on it again.

### A cloud run

The button starts `kitt cloud` ([Tickets in the cloud](#tickets-in-the-cloud)) for the issue: no lane, no herdr. Set the repo's cloud runs up first.

**Type `/kitt:factory-setup linear` in Claude Code, in the repo.** It checks what the button needs, writes the file below once you agree and keeps what else is in it, tells you what to switch on in Linear, and tries a click that starts nothing. By hand:

1. In Linear's desktop app, Settings → Code & reviews → Configure coding tools: turn on **Custom script**.
2. Put this into `~/.linear/coding-tools.json` (on Windows `C:\Users\<you>\.linear\coding-tools.json`; Linear writes an example there on the first use, replace its `openIssue`):

```json
{
  "openIssue": {
    "path": "~/.local/bin/kitt.exe",
    "args": ["cloud", "{{issue.identifier}}", "--open"]
  }
}
```

If the file is there already, change only its `openIssue`. `path` is where your kitt is, in full or with a leading `~/`: `~/.local/bin/kitt` on macOS (nobody has tried the button there yet). `kitt cloud --help` has to name `--open`, else this kitt is too old. On Windows Linear takes an `.exe` or a `.ps1`, not a `.cmd`.

3. On an issue: **Open in → Custom script** (`W` then `O`). Linear asks for a directory: any folder will do, such as the one your repos are in. kitt goes by the issue's team, not by the folder.

Linear opens a terminal window with kitt in it. The session opens in the browser, and the window shows its link, or why nothing was started: a repo without cloud runs, a ticket that is under way already. On Windows the window stays open until you close it.

The issue's team picks the repo: the registered one whose `kitt.toml` has that `team` under `[tracker]`. When several share a team, give Linear the folder of the one you mean, or add `"--repo", "<name>"` to `args`: the button then serves only that repo. The token stays in kitt's own folder: it is not in this file, and kitt never prints it. Each click starts a real run, which counts against your Claude usage.

The same from the shell: `kitt new ENG-123 --branch user/eng-123-fix-login --prompt "…"`. A lane is then also named by its ticket, in any case: `kitt focus eng-123`. Given alone, a name is a ticket only with an upper-case team key (`kitt new ENG-123`; `kitt new fix-2` is a plain name); with `--branch` or `--prompt-env` any case is. Two branches that end alike (`user/eng-1-x`, `tom/eng-1-x`) would give one lane name; the second is refused with the first lane's branch named, and `kitt new ENG-1 --branch tom/eng-1-x --name eng-1-x-tom` gives it a name of its own.

A Linear lane shows its ticket in the dashboard where an issue lane shows its number, and `kitt ls --json` carries it as `Ticket`.

## Tests

`[test]` in `kitt.toml` names the lines of each layer, run from the lane's root with the placeholders filled (`{port}`, `{lane}`, `{db:KEY}` and the rest):

```toml
[test]
unit = ["npm test"]
db   = ["npm run test:db"]      # may use {db:DB_URL}
e2e  = ["npm run e2e"]
```

`kitt test [lane]` runs `--unit` (the default), `--db`, `--e2e`, or `--changed`. Each line prints as `kitt check` prints its checks (the line as written, a database value never shown, a failing line's last output below it); every line runs, and the exit status is 1 when any failed. An unknown key under `[test]` is an error, and a layer with no lines says so.

`--db` first puts the database right through the `[db]` driver: started when it is down, then reset to the lane's migrations and seed (`kitt db use`) when another lane owns it, none does, or migrations are pending. The hosted guard applies, and a target that is not local is never reset. A repo without `[db]` gets an error that says so.

`--changed` runs the `checks` of the apps the lane touched, the ones `kitt check` would pick, and not the repo's own `checks`.

## Ship

`[ship]` shapes the pull request; every key is optional:

```toml
[ship]
draft = true                    # default: false
title = "{ticket}: {title}"     # default: the lane's last commit subject
body = """
Closes {ticket}

## Checks

{checks}

## Proof

{proof}
"""
```

`{ticket}` is the Linear ticket (`ENG-123`) or the GitHub issue (`#412`), `{title}` and `{url}` the issue's, `{branch}` the lane's branch, `{checks}` the check lines just run with their results, `{proof}` the last proof's verdict, shots, note and age, or `no proof`. The default body is `Closes {ticket}`, the checks and, when the lane has one, the proof.

`kitt ship [lane]` runs `kitt check`, then pushes the branch once (`git push -u origin <branch>`) and opens `gh pr create --draft` into the lane's base: the branch given to `kitt new --base`, the lane a fork was made from, else the repo's base, so a stacked lane targets its parent. It refuses, pushing and opening nothing, when a check fails, tracked files have uncommitted changes (they would not be in the pull request) or the lane's proof is failed, still running or stale (the code changed since it); a lane with no proof needs none. `--force` ships anyway and the body ends with `shipped with --force: <what was ignored>`. `--dry-run` prints what it would do.

When the branch has a pull request already, `kitt ship` opens no second one: it pushes once more only when the branch is ahead of origin's copy (a diverged branch is not pushed) and says what it found.

**Drafts first.** `kitt ship` always opens a draft. With `draft = true` everything else in kitt that opens a pull request does too: a lane's agent (its prompt says `gh pr create --draft`, unless `[agent] prompt` replaces that prompt) and pr-watch's **Push & open PR** key. It is read when the lane is made and when the key is pressed; pull requests that are open already stay as they are. Both dashboards, `kitt ls` and `kitt overview` show a draft as one, whatever else it waits for.

**A draft stays a draft.** `kitt ship` never marks a pull request ready. `kitt ship --ready [lane]` does, for an existing pull request, and is the only path to `gh pr ready` in kitt. It is a person's step: agents and skills are expected never to pass it.

## The test card

A lane ends with a **test card**: one comment on the ticket that says what is new, how to try it, what was checked and what was not. It is for the person who decides on the merge. The lane's agent writes it; you can too.

```
kitt card init               # starts the card outside the repo and prints what belongs on it
kitt card post               # puts it on the ticket; again: the same comment, edited
kitt card post --dry-run     # prints it instead
kitt card                    # where the lane's card is, and whether the code changed since
kitt card pair before.png after.png --crop 0,400,1080,900   # two shots side by side, cut to what changed
```

It goes on the lane's ticket, Linear or GitHub, else on the ticket the tracker links to the pull request, else on the pull request itself. A ticket only the branch name suggests gets nothing. The last line names the branch, the pull request and the commit; by it kitt finds its own comment again when the lane was made anew. The text is at most 2500 characters, a line left from the template is refused, and so are uncommitted changes to tracked files.

**Pictures** are Markdown images with a path relative to the card, at most three. Linear hosts them; GitHub takes none from kitt, so the card says they stay on your machine. One more than 2.6 times as high as wide is refused: nobody can read it in a ticket. A lane that ran on a hosted database posts none. How much a repo wants is `[proof] mode` in `kitt.toml`:

| `mode` | |
|---|---|
| `"suggest"` (default) | the card comes without pictures; for a change worth looking at the agent names the one it would add, and you decide |
| `"required"` | a card needs at least one, or `--not-visible "why"` |
| `"off"` | a card with pictures is refused |

## Prove

`[[journey]]` in `kitt.toml` names a proof kitt can make by itself:

```toml
[[journey]]
name = "plan-week"
run  = "maestro test flows/plan-week.yaml --screenshots \"{shots}\""   # or: npx playwright test --output \"{shots}\"; quote {shots}: the folder may hold a space
note = "the week as the athlete sees it"                          # what it shows, for the proof page
[journey.env]
APP_USER = "athlete-{slot}@example.com"                            # values may use placeholders
```

`run` is a command line run from the lane's root; `{lane}`, `{slot}`, `{port}`, `{db:KEY}` and the rest are filled, and `{shots}` is a fresh, empty directory in kitt's own folder (not the repo) for the PNGs the journey writes. It is removed after a pass; after a failure it stays, and the failure message names it, so the journey's own failure screenshots and logs can be read. A key kitt does not know, a missing `name` or `run`, or a name used twice is an error.

`kitt prove <journey> [lane] [--keep-db] [--hosted] [--no-post]`:

1. `kitt proof begin` runs as it does by hand, so its rules apply: the hosted guard, the database reset to the lane's seeded state unless `--keep-db`, the hard lease and the emulator.
2. The journey runs with its `env`. Its output is scrubbed of database values.
3. Every PNG under `{shots}`, subfolders included (Maestro writes `<date>/<flow>/screenshots/`), goes into the proof, ordered by its path relative to `{shots}` and labelled by its file name, then one `proof shot` labelled "<journey>: final screen" (when the lane has an app on the emulator).
4. `kitt proof end`: pass when the command exited 0, fail otherwise, the note being the journey's `note` and the last lines of its output. The proof always ends, so the emulator and the stack are released also when the journey fails, cannot start, or is interrupted; `kitt prove` exits 1 on a fail.

**Posting.** A lane with a ticket gets the proof posted through its tracker, unless `--no-post`. With Linear, each shot is uploaded (`fileUpload`, then a PUT to the address Linear returns, without the API key) and one comment carries the verdict, journey, note, age and the images inline. With GitHub, the comment has the verdict and note and says the images stay local. A posting failure warns and leaves the proof as it is. Neither the key nor an upload address's signed query string is ever printed. A lane with no ticket or issue posts nothing. `--hosted` implies `--no-post` (the output says so), and a proof stamped with a hosted database is never posted: those screens show real people's data and no shot goes to a third party. The note and output are scrubbed of `{db:KEY}` values and of the tracker key before they reach the proof page or the tracker.

`kitt ship` refuses a lane whose last proof failed or is stale; `kitt prove` is how to get a fresh one.

## Proof sheets

For looking at a change in detail, when you ask for it: `/kitt:proof-sheet` in the lane's Claude Code session, with what it should show if you like. You get the sheet as a private HTML artifact, or as a file where the session cannot publish one. It is not part of a lane's normal end.

A proof's shots say little on their own. A **proof sheet** is one picture per issue that shows the change: the shots laid out in panels, what changed drawn onto them and numbered, a verdict per acceptance criterion, and the versions the proof went through. With the kitt plugin, its `prover` agent (on Sonnet) takes the shots and writes the sheet's spec (`proof.json`) after reading them; kitt draws it with headless Chrome (Chrome, Chromium or Edge; `KITT_CHROME` names another) and keeps one comment per issue up to date with it.

```
kitt prove plan-week --no-post        # the run: shots into the lane's proof
kitt proof sheet init                 # the issue's sheet folder: shots copied in as v1-*, proof.json started
kitt proof sheet marks before.png after.png   # boxes around what differs, as marks to paste
kitt proof sheet --grid               # the sheet with a pixel grid over every shot, to place marks by
kitt proof sheet                      # draw it: <issue>-v<n>.png next to proof.json
kitt proof sheet html                 # the sheet as one HTML file with its shots in it (drawing it writes this too)
kitt proof sheet post                 # upload it and post, or edit, the issue's one proof comment
kitt proof sheet prune --dry-run      # what would go: the proofs of done or canceled issues
```

A sheet lives outside the lane, so it outlives it: `<kitt home>/proofs/<repo>/sheets/<issue>/`, with `proof.json`, a `shots/` folder and per version one PNG (for the tracker) and one HTML page. The page holds its shots and fonts, fits its window, shows a shot at full size on a click, and is what `kitt proof open` and the dashboards open. Without an argument the commands work on the current lane's issue; they also take the spec, its folder or the issue (`ENG-123`, `#412`).

**Panels.** `compare` puts the same screen before and after side by side with a numbered "What changed" list: every change to an existing screen, and a bug's symptom and fix. `feature` shows something new with numbered notes; `sequence` the steps of a flow with a chevron between them.

**Drawing on the shots.** A mark is in the pixels of the shot file:

| kind | fields | draws |
|---|---|---|
| `box`, `circle` | `x`, `y`, `w`, `h` | an outline around something |
| `arrow` | `from`, `to` | an arrow pointing at it |
| `highlight` | `x`, `y`, `w`, `h` | a marker-pen fill over it |
| `path` | `points` | a freehand line: an underline, a stroke around an odd shape |
| `note` | `x`, `y`, `text` | a short label written onto the shot |
| `redact` | `x`, `y`, `w`, `h` | a solid block over private data, drawn under everything else |

`n` puts a numbered badge on a mark, which must match a line of the panel's `changes` or `notes`. `tone` is `accent`, `ink`, `warning` or `danger`; without it a mark on an after shot is the accent and one on a before shot dashed ink. A mark outside its shot is refused, naming the shot's size (the usual cause is reading coordinates off a scaled view).

`kitt proof sheet marks <before> <after>` compares two shots of one screen at one size and prints a box per changed region, numbered top to bottom, as JSON to paste into the after shot's marks; the phone status bar is left out unless `--all`, and `--out preview.png` draws them. `kitt proof sheet grid <shot>` draws a shot with its pixel grid; `kitt proof sheet --grid` the whole sheet so (written to `<issue>-v<n>.grid.png`, never posted).

**The spec.** `issue` (the tracker's id, checked against `[tracker]`), `title`, `verdict` (`pass`, `partial`, `fail`), `summary`, `after` (`"<branch> <sha>"`), `panels`; optional `subject` (whose account; `athlete` is read too), `journey`, `before`, `checks` (`{ac, result: proven | not proven | not visible, note}`), `history` and `comment`. A field kitt does not know is an error, as is every bad field, each named with its path.

**Versions.** `kitt proof sheet init` after a new proof on a new commit moves the spec to the next version: v1 goes into `history` if there is none, a line for the new version is added (its note is the agent's to write), `after` and `verdict` become the new proof's, and the shots are copied in as `v<n>-*` next to the old ones. Each version renders to its own PNG; the sheet shows "Version n" and the last three versions. `post` edits the same comment, so the issue shows the latest sheet only. A comment deleted by hand is posted again.

**Posting.** Linear hosts the PNG and the comment shows it inline: the verdict, summary, journey, subject and commit, the sheet, one line per criterion. GitHub cannot host it, so the comment says where the sheet is. kitt's own older proof comments on the issue are removed (only kitt's account's, only those that open with `**Proof`; the test card stays). A sheet made from a hosted-database proof (`init --hosted`) is never posted.

**Pruning.** `kitt proof sheet prune` removes a lane's proof folder and a sheet folder once the issue is done or canceled (the comment keeps the record). It keeps folders without an issue in their name, of open or unknown issues, of lanes that still exist, and sheets never posted. A person runs it; agents never do. With `prune = true` under `[proof]` in `kitt.toml`, `kitt rm` and `kitt rm --merged` prune the repo's proofs after removing lanes; it is off unless a repo turns it on.

**The look.** Without configuration a sheet is in kitt's look: a dark ground, kitt's blue, the system fonts, and the wordmark in the footer. A repo makes it its own in `kitt.toml`, every key optional:

```toml
[proof.sheet]
theme   = "dark"                                  # or "light": the look the colors start from
subject = "Athlete"                               # the label of the spec's subject
footer  = "Proof sheet for {issue}"               # {issue} and {version} are filled
logo    = false                                   # no kitt wordmark
tokens  = "packages/design-tokens/colors.json"    # a JSON file the colors may name values of

[proof.sheet.colors]                              # a hex color, or a dotted path into tokens
canvas = "dark.background"                        # canvas panel ink secondary tertiary border rim
accent = "semantic.accent"                        # accent accentInk pass warning danger
pass   = "dark.text"                              # a Pass and a proven check; the accent when left out

[proof.sheet.fonts]                               # font files, relative to the repo
regular = "apps/mobile/assets/fonts/Satoshi-Regular.otf"
medium  = "apps/mobile/assets/fonts/Satoshi-Medium.otf"
bold    = "apps/mobile/assets/fonts/Satoshi-Bold.otf"
badge   = "apps/mobile/assets/fonts/Switzer-Bold.otf"   # the numbers and the labels
```

## How lanes stay apart

- **Ports.** Each lane holds a slot; an app listens on its base port plus ten per slot (Metro 8081 in the main checkout, 8091 in the first lane). `kitt env` prints a lane's ports.
- **Env files.** The gitignored files named under `link` are symlinks into the main checkout, so every lane sees the same secrets and an edit reaches all of them.
- **The emulator.** One device, one installed dev client. `kitt emu` makes the lane's ports reach it and sends the client to the lane's Metro; no native build. Before it loads a bundle, kitt checks the dev client there (`kitt client`, also a check of `kitt doctor --lane`). A proof holds a lock, so two agents never load over each other; `kitt who` says who has it. A running proof stays on the device it began on: a device started meanwhile does not take its shots, and if that device goes away `kitt proof shot` says so instead of switching.
  - Android (any OS): an emulator or phone through `adb`; the ports are `adb reverse`d.
  - iOS (Mac only): a booted simulator through `xcrun simctl`; it shares the Mac's network, so nothing is reversed. Screenshots come from `simctl io screenshot`. `kitt doctor` says whether `axe` or `idb` is installed; without either an agent can open screens only by deep link. Run inside a repo, it picks the device that repo's `[emulator]` asks for.
  - kitt uses whichever is running, an attached Android device first. `platform = "ios"` (or `"android"`) under `[emulator]`, or `KITT_PLATFORM`, picks one; `serial` names an adb device, `simulator` a simulator by name or UDID.
- **The dev client.** Lanes never build native code; the device's one dev client must hold the lane's. kitt knows a client's native code by its fingerprint (Expo's `@expo/fingerprint`, a hash of the native modules, the SDK and the app config) and keeps it under the stamp of the install it made (Android's install path, a simulator's container: a new install changes it). `kitt client` says `current`, `stale` (another fingerprint), `missing`, or `unknown` (installed by hand: kitt cannot tell). `kitt emu`, `kitt focus` and `kitt proof begin` refuse a missing client and warn about a stale one: the fingerprint can also change for something the device never sees (an iOS entry, on Android), or because the lane's packages are older than its lockfile (`kitt setup`).
  - `kitt client build [lane]` builds the lane's native code and installs it: in a clone of kitt's that shares the repo's objects (no worktree, no lane), checked out to the lane's content, committed or not, at a short path (`C:\kitt\<repo>` on Windows, `KITT_CLIENT_DIR` moves it). The short path is the point: CMake's ninja on Windows fails past 260 characters, and a native build repeats the source path inside its object paths, which a lanes folder pushes past the limit. Its env files are linked like a lane's, its setup runs when its lockfiles change, and the native folders an Expo app generates (`android/`, `ios/`, when gitignored) are made again only when the fingerprint changed. On Windows the short path is not enough by itself: the ninja the Android SDK's CMake 3.22.1 ships (1.10) cannot reach past 260 characters at all, and React Native libraries' codegen paths pass it on their own. ninja 1.12 can (Windows' long paths must be on), so kitt finds one on the machine (`KITT_NINJA`, `PATH`, Visual Studio's C++ CMake tools, another SDK CMake), keeps a copy of the SDK's CMake with it under `C:\kitt\cmake\`, and points the build checkout's `android/local.properties` there (`cmake.dir`); the SDK stays as it is. Without one the build stops before it starts and says what to install. An Android build is kept as its APK by fingerprint and ABI, so a device that lost the app gets it back in seconds. The build takes the emulator like a proof does, so it never replaces the app under another lane's proof.
  - On the app in `kitt.toml`: `fingerprint` (a line printing the hash, `{platform}` filled; Expo's CLI when empty), `client_build` (a line that builds and installs, `{platform}` and `{device}` filled; `expo run:{platform} --no-bundler --device {device}` when empty), `bundle_id` (the iOS bundle id; when empty `package`, or app.json's when `package` is app.json's too).
- **A phone.** A device on the Wi-Fi cannot reach the `localhost` a lane's app is told. `kitt phone` starts a second Metro next to the lane's (8112 beside 8111), with every local address in the app's env replaced by this machine's address on the network, and prints a code the phone's camera opens the dev client with. The lane's own Metro and the emulator are untouched; `kitt down` stops both. `--host` names the address where the machine has several. The replaced values are those kitt passes as the Metro's environment (`env_files`, `[app.env]`, `port_env`); Expo CLI's loader does not overwrite a variable the process already has (read from `@expo/env`'s source, not run), so they win over the lane's `env_out` file in that directory. A `localhost` URL that lives only in a `.env` file kitt does not read is not rewritten for the phone.
  - **`phone = "shared"`** on the expo app is for an app that turns `localhost` into its Metro's host by itself (from `expo-constants`' `hostUri`): the phone then loads the lane's own Metro, no second one, one bundle for the emulator and the phone.
  - **The phone as one device: `kitt phone use [lane]`** (the dashboard's `h`). kitt runs a relay on `[device] port` (default 8080) for the network, and the dev client keeps that one address: the relay passes every connection on to the Metro of the lane on the phone. Sending another lane points it there and broadcasts a reload through the Metro the app still talks to (what `r` in Metro's terminal does), so the app comes back on the new lane's bundle; the old connections close a few seconds later. The relay counts the connections the phone holds, which is how `kitt phone status` and the dashboard's header know it is there. `kitt phone off` ends it. The port must be let through the machine's firewall for the private network, like the lanes' backends.
- **An app run only by the lanes that change it.** `own = "touched"` on an app (an API built into a container) starts it in a lane only when the lane changes its files or was made for it (`kitt new --apps`, `kitt pr`). Every other lane's `{port:api}` is the main checkout's port, and `kitt up` starts the main checkout's when it is down. Five lanes on the app are then one API, not five containers.
- **A lane per pull request.** `kitt pr <n>` checks a pull request out as a lane of its own: its branch, tracking origin's, so a commit there goes to the PR, about the apps it touches, the issue it closes as its ticket. A PR whose branch has a lane already is that lane. `kitt review <n>` does the same, then starts its servers and shows the phone's code; `--rebase` puts it on its base first, `--check` runs the checks after, and with no number it lists the PRs' lanes. A fork's PR is checked out detached, runs on the main checkout's kitt.toml (a fork's file is not trusted to run commands), and cannot be pushed to. On the board, `enter` on a PR opens its lane and `v` tries it out.
- **Shared apps.** An app marked `shared` runs once, from the main checkout, for every lane (a database, a backend whose port is fixed).
- **One stack at a time.** Where a machine cannot run every lane's servers at once, `[stack] mode = "single"` keeps one lane's stack up. See [Single stack](#single-stack).

## kitt.toml

Everything project-specific lives in the repo, in `kitt.toml`.

**With Claude Code: `/kitt:setup`**, in the repo's main checkout. Claude starts from what kitt detects, reads the scripts, CI and docs for the rest (dev commands, ports, checks as CI runs them, env files, database, tests), asks you what no file says (GitHub or Linear, rules for the lanes), writes the file, checks it and tries it in a lane it removes again. In a repo that has a `kitt.toml` it only fills in what is missing. A Linear key you type yourself, into `kitt tracker login` in your own terminal.

Without it, `kitt init` writes the file:

```
kitt detect <path>      # look first: what kitt sees in a repo; registers and writes nothing
kitt init               # the wizard: each detected piece shown to keep, edit or drop, then written and registered
kitt init --agent       # an agent reads the repo first (justfile, Makefile, CI, AGENTS.md) and fills in dev commands, checks, ports
kitt init --home        # write into kitt's own folder, for a repo that is not yours to add a file to
```

Detection alone finds the apps (Expo, Next, Vite, anything with a `dev` script, a Python backend), their checks from `package.json` scripts, the package manager from the nearest lockfile, and the gitignored `.env` files to link. What it cannot see, the agent or you add: which env file means local, how the apps find each other, what CI really runs. The wizard does not ask about `[tracker]`, `[test]`, `[db]` or `[agent] rules`: add them in the file, or use `/kitt:setup`. Run again over an existing file, `kitt init` keeps those sections but not the comments.

`kitt config test --repo <name>` says what is wrong with the file: a value kitt cannot read, two apps on one port, or a key it does not know and would ignore.

Which apps a lane touched is never stored. kitt reads it from git each time: the files that differ from the base branch, matched to the app whose `dir` they lie in.

```toml
name = "example-app"
base = "master"
link = ["apps/mobile/.env", "apps/mobile/.env.supabase.local"]

[emulator]
reverse = [54321]            # ports besides the apps' own the device must reach
# platform = "ios"           # android | ios | auto (default); KITT_PLATFORM overrides
# simulator = "iPhone 17"    # an iOS simulator by name or UDID; serial = an adb device

[proof]
mode = "suggest"             # pictures on the test card: "off", "suggest" (default) or "required"
guide = "docs/proof.md"      # or the text itself: test accounts, how to reach a screen
# prune = true               # kitt rm also removes the proofs of done or canceled issues (default false)
# [proof.sheet]              # how proof sheets look: see Proof sheets

# [stack]
# mode = "single"            # one lane's servers at a time (default "parallel")
# keep = ["db"]              # apps the single mode never stops, beside the shared ones
# lease_ttl = "20m"          # how long a quiet holder keeps the stack

[[app]]
name = "mobile"
kind = "expo"                # expo | web | backend
dir = "apps/mobile"
port = 8081
dev = "bunx expo start --dev-client --clear --port {port}"
env_files = [".env.supabase.local"]
setup = ["bun install --frozen-lockfile"]
checks = ["bun run typecheck", "bun run lint", "bun run test"]

env_out = ".env.development.local"   # gitignored: kitt writes [app.env] into it on every start

[app.env]
EXPO_PUBLIC_API_URL = "http://localhost:{port:api}"
```

`[cloud]` is only for [tickets in the cloud](#tickets-in-the-cloud): how the project's database and api run in a Claude cloud session. Your lanes never use it, and a repo without a backend does not need it.

```toml
[cloud]
install = ["docker pull postgres:17"]                # what a cloud machine lacks (a CLI, images)
start = ["docker compose up -d"]                     # brings the stack up and returns
ready = ["curl -fsS http://localhost:8000/health"]   # exits 0 once the stack answers; needed with start
stop = ["docker compose down"]
# stack_wait = "10m"       # how long start and ready may take together
# checks_wait = "10m"      # how long a run waits for its pull request's checks
```

An app's `cloud_dev` starts it there in place of `dev`, such as Expo's web version instead of the dev client. More in [docs/cloud-plugin.md](docs/cloud-plugin.md#a-project-with-a-database-or-an-api).

`[app.env]` reaches the dev server as its environment. Some setups read env files into the client bundle with those files winning over that environment, so a linked `.env.local` from the main checkout can send every lane's app to the main checkout's api. `env_out` names a file in the app's directory that `kitt up` writes the lane's `[app.env]` and `port_env` values into, sorted, mode 0600, before it starts the app; env files' values are never copied into it. Pick one the bundler reads last and the repo ignores; kitt warns when git would commit it and refuses a symlink (a linked file is the main checkout's). Expo CLI's own loader is not one of them: it leaves a variable the process already has alone, as its source reads (not run here). `env_out` matters where something else reads the files (an `app.config.js` that loads dotenv with `override`, `react-native-dotenv`) or Metro is started without kitt's environment; more in [docs/single-mode.md](docs/single-mode.md#what-is-written).

The file's name decides whether it wins. Expo reads `.env.development.local`, `.env.local`, `.env.development` and `.env`, the first winning; when `.env.local` is linked from the main checkout, use `.env.development.local`. For an `expo` app, `kitt up` and `kitt doctor` warn when a file under `link` in the app's directory comes before `env_out` in that order (other kinds are not checked: Vite and Next order their files differently).

Values are written so dotenv reads them back as they are: a line break as `\n` in double quotes, a value with a double quote in single quotes, `$` as `\$`.

kitt remembers what it started each app with. When the command, the environment or `env_out` changes, the next `kitt up` or `kitt focus` restarts that app instead of leaving the old one running. This holds only for apps a kitt with `env_out` started: a Metro started before is left running as it is, so after upgrading run `kitt down` and `kitt up` once.

`{port}`, `{port:<app>}`, `{lane}`, `{slot}`, `{root}`, `{main}` and `{base}` (`origin/<base>`) are filled per lane. `lazy = true` defers an app's setup and start until it is named; `shared = true` runs it once for all lanes.

`dev` runs in a herdr pane, in your shell; `setup` and `checks` run through `cmd /C` (`sh -c` elsewhere), and so does every other command line in the file. In the herdr app `dev` does too.

On Windows a `;` does not separate commands: `echo a; echo b` prints `a; echo b` and exits 0, so the second part never runs. Write `&&` (stop at a failure) or `&` (go on anyway; `sh` puts the first part in the background instead). kitt warns about a `;` outside double quotes when it runs such a line, and runs it as written.

`checks` at the top of the file (before any `[table]`) are the repo's own: `kitt check` runs them from the lane's root after the apps' checks, whatever apps were touched. This is where CI's diff-wide steps go, e.g. `checks = ["bun run lint --diff {base}"]`. `kitt check --app worker` runs one app's checks only. A check that fails makes `kitt check` exit 1; a step CI only reports (coverage) ends in `|| exit 0` to be as lenient here (not `|| true`: Windows has no `true` outside Git Bash).

### A check to release on: `--strict`

`kitt check` is for work in progress: it reads the lane's own `kitt.toml`, takes uncommitted files as they are, and has nothing to say about an app it does not know. Where something is released on the result, ask for more:

```bash
kitt check --all --app web --strict --json > ../run.json   # outside the checkout: a new file in it is an uncommitted change
kitt check --verify ../run.json --app web                  # later: does it still hold for the code as it is now?
```

`--strict` runs the checks the **base commit's** `kitt.toml` lists, and exits 0 only when every one of them ran and passed. It refuses, before it runs anything:

- an app the base does not have, or nothing to check;
- a lane whose `kitt.toml` dropped, changed or added a check;
- a checkout with uncommitted or untracked files;
- a change to an acceptance file: `acceptance = ["tests/acceptance", "package.json"]` at the top of `kitt.toml` lists files and folders a lane may not change. The base commit's list counts. A check like `bun run test` is only as fixed as the script behind it, so list the `package.json` that holds it.

A failed setup or a red check fails the run, and so does a commit or a file changed while it ran. In the main checkout setup is yours, as always: kitt does not run it there, and the report says `not_run`.

The base is where the lane left its base branch; `--base <commit>` pins it. `--run-id` names the run (1 to 32 of `a-z`, `0-9`, `-`), else kitt makes one up. With `--app` the repo's own checks are left out, strict or not, so put what must run into the app's `checks`.

`--verify` runs no checks. It fails when the commit moved, a file changed, an acceptance file differs from the base, or the report lacks a passed result for a check the base requires. `--app`, `--base` and `--run-id` say which run it has to be. The file is trusted as kitt wrote it: it is not signed. `--json` works without `--strict` too, as the plain check in JSON. Fields: [docs/contract.md](docs/contract.md).

### Doctor for a lane

```
kitt doctor --lane [lane]          # one line per check: "✓ name", "! name  warning: ..." or "✗ name  fix: ..."; exit 1 when one fails
kitt doctor --lane --json          # the same as [{name, ok, fix, warn}] for mods and scripts
```

It only looks: it never starts, stops, resets or seeds the database and writes nothing. It checks, where each applies, that the lane is set up and installed; with `[db]`, the database CLI for the kind (and Docker answering, for Supabase), the database up, this lane as its owner (else `kitt db use`), no pending migrations, the `check` lines passing (else `kitt db seed`) and no hosted record on the lane (else `kitt down`); that the `env_out` files `kitt up` writes exist and are not symlinks; and a device for a repo with an expo app. A repo adds its own tools without kitt knowing them:

```toml
[[doctor.check]]
name = "e2e"
run = "bunx e2e --version"      # from the lane's root; {db:KEY} and the other placeholders are filled
fix = "bun add -d @e2e-dev/cli" # what the failing line says to do
```

A check that uses `{db:KEY}` while the database is down fails with "run `kitt db up`" instead of running. Plain `kitt doctor` says what kitt itself needs.

### Forks, status and cleanup

```
kitt fork <slice>            # sub-worktree <lane>-<slice> on branch <lane-branch>-<slice>, from the lane's tip, installed
kitt status [lane]           # ports, who holds the stack, the database host and project ref the env files point at
kitt rm --merged --dry-run   # which lanes would go: PR merged, tip on the remote, tree clean; the rest is kept with a reason
```

A fork is for an implementer agent that must commit with the repo's hooks. It is made by `git worktree add`, which carries neither `node_modules` nor what an install writes into the worktree (husky's `.husky/_`, the folder `core.hooksPath` points at: without it git skips every hook silently). So a fork runs the same setup as a lane, and kitt warns when `core.hooksPath` still points at nothing. Bring the fork's commits back with `git merge <fork branch>` in the lane; `kitt rm <fork>` then removes it and its branch without `--force`, and refuses while it holds commits the lane's branch lacks.

Until a repo has its own `kitt.toml` on its base branch, a copy at `<kitt home>/repos/<repo folder>.toml` stands in; the repo's file wins once it exists.

## Database

A repo whose apps need a database says so in `[db]`. kitt then starts, stops and asks it the same way in every repo, and hands its addresses and keys to the apps without anyone copying them.

```toml
[db]
kind = "supabase"            # supabase | command
dir = "."                    # where the database project lives, from the lane's root
seed = ["make seed"]         # run from the lane's root by kitt db seed
check = ["make seeded"]      # exits 0 when the seed is there; kitt db status runs it
# local = ["postgres"]      # exact host names or IPs that count as this machine beside loopback (a compose service, a box on the LAN)

[[app]]
name = "api"
[app.env]
DATABASE_URL = "{db:DB_URL}"
```

Two kinds:

- `supabase` runs the Supabase CLI in `dir`: `supabase start`, `supabase stop`, `supabase status -o env` for the values, `supabase migration list --local` for the migrations the database has not applied.
- `command` runs the repo's own lines, for a Compose Postgres or anything else, from `dir`:

```toml
[db]
kind = "command"
dir = "infra"
up = "docker compose up -d db"
down = "docker compose stop db"
status = "docker compose exec db pg_isready"   # exits 0 when the database is up
env = "./print-env.sh"                          # prints KEY=VALUE lines, for {db:KEY}
```

`up`, `down` and `status` are required; `env` only where something uses `{db:KEY}`. A key kitt does not know, a `kind` that is missing, or a `command` section without its lines is an error that names it. `up`, `down`, `status` and `env` are not allowed under `kind = "supabase"`.

`{db:KEY}` works wherever `{port:<app>}` does: `[app.env]`, `env_out`, an app's `dev`, `setup`, `stop` and `checks`, the repo's `setup` and `checks`, and the `seed` and `check` lines. It is filled from the database's own output (for Supabase `API_URL`, `DB_URL`, `ANON_KEY`, `SERVICE_ROLE_KEY`, `PUBLISHABLE_KEY` and the rest of `supabase status -o env`), and only while the database is up.

A database value can be a secret, so kitt prints a line with `{db:KEY}` as written in kitt.toml (`{port}`, `{lane}` and the other placeholders filled) and runs the filled one. What a command prints is scrubbed the same way: a database value of eight characters or more in its error or output shows as `{db:KEY}`. The one place it can still show is a `dev` line, which the shell types into the dev pane.

A command needs the database only for the lines it is about to run. `kitt up` and `kitt phone` need it for the app's `dev` and `[app.env]`, `kitt check` for the check lines, `kitt down` for `stop`, `kitt setup` for `setup`, `kitt db seed` for the seed lines. Where such a line uses `{db:KEY}` and the database is down, that command stops with "run `kitt db up`" and never runs the line with the placeholder left in; a `kitt check` of plain lint and test lines passes either way. kitt never falls back to another value.

```
kitt db up [lane]       # start the database; says so when it is up already
kitt db down [lane]     # stop it
kitt db status [lane]   # kind, target, up or not, pending migrations, seed check: one fact per line
kitt db seed [lane]     # run the seed lines; refuses while the database is down or not local
kitt db reset [lane]    # wipe it to this lane's migrations and seed, then run the seed lines
kitt db use [lane]      # the same as reset, under the name that says the lane now owns it
```

`kitt db status` says whether the address the database gives is local or hosted, its host and, for Supabase, the project ref (never a password or a key), the migrations of this lane it has not applied (a `command` database does not report them), and whether the `check` lines pass. `kitt status` points to it with one line when `[db]` exists.

### Hosted databases

With `[db]` in kitt.toml, an app never starts against a database that is not on this machine by accident. Before `kitt up`, `focus`, `claim`, `proof begin`, `phone` and `new --up` start anything, kitt reads each app's environment as it would start (its `env_files`, the linked files in its directory, `[app.env]` with `{db:KEY}` filled; the lane's own values win over a linked file). A database variable (by name, like `DATABASE_URL` or `EXPO_PUBLIC_SUPABASE_URL`, or by a `postgres://`-style value) whose host is not loopback and not named in `local` makes the command refuse, naming every offender on its own line: the app, the variable, the file it comes from (marked "linked from the main checkout" when it is one of the `link` files), the host and, for Supabase, the project ref. A repo without `[db]` is never checked.

The guard fails closed. A value kitt cannot read (a password with `[`, a space or a bad `%` escape), a list of hosts where any is not local, a query with `host=` or `hostaddr=` that names another host (libpq prefers it over the authority) and a query with `service=` are all offenders, and the refusal says the value is not understood (never printing it). A value is local only when every host it names is local.

`local` takes exact host names or IP addresses, never a wildcard: an entry with `*`, `?` or `[` is a config error that names it. A lane's own kitt.toml can edit `local`, so every refusal and `kitt db status` print the list when it is not empty.

```
kitt: refusing to start: a database variable points at a database that is not local
  api  DATABASE_URL  from apps/api/.env.local (linked from the main checkout)  ->  db.abcdefgh.supabase.co (project abcdefgh)
set the variable in kitt.toml from {db:KEY} to use the local database, or pass --hosted to start against this one on purpose
```

`--hosted` is the way through, on `up`, `focus`, `claim`, `proof begin`, `phone`, `new --up` and `db seed`. The dashboard never passes it and shows the refusal text. `kitt db seed` has its own check: it refuses unless every address the database reports (`DB_URL`, `API_URL` and any other URL-valued key) is positively local, when the database reports no address, and when its env cannot be read; `--hosted` seeds a database that is positively hosted, on purpose.

A start with `--hosted` is remembered per app: starting an app updates only its own entry (dropped when it starts local), `kitt down` clears the entries of the apps it stops, and the lane is hosted while any entry remains. `kitt status` and `kitt db status` begin with a `hosted` line, `kitt ls --json` carries a `Hosted` field, the dashboards (the TUI and the herdr app) mark the row `hosted`, and a `kitt proof begin --hosted` over a hosted database stamps the proof, whose page shows "hosted database: <host> (<ref>)" beside the verdict.

`[db.hosted_env]` adds variables to the apps started with `--hosted` against a hosted database, for read-only options:

```toml
[db.hosted_env]
PGOPTIONS = "-c default_transaction_read_only=on"
```

That is best effort. It reaches only clients that read the variable (libpq and the drivers built on it); a hosted service's HTTP API, an ORM that sets its own session, or a tool run by hand is not stopped. The guard reads the files and values kitt knows about: a secret an app fetches at run time, or an env file that is not in `env_files` or `link`, is not seen.

### Reset, use and the database following the stack

`kitt db reset` brings the database to this lane's state: `supabase db reset --local` for the Supabase kind (this lane's migrations and its `seed.sql`), the `reset` line for the command kind, then the `[db]` seed lines. Every reset records the lane whose migrations it applied as the database's owner (per repo, in kitt's state), so the next lane to take the stack knows whose schema the database holds; `kitt db use` is the same thing under the name that says so. `kitt db status` shows the owner. A `command` database without a `reset` line is never reset: `reset`, `use` and the follow below say so and do nothing. Both refuse, with no override (`--hosted` included), unless every address the database reports (`DB_URL`, `API_URL` and any other URL-valued key) is positively local, and also when it reports none or its env cannot be read (that error is the refusal): resetting a hosted database is never kitt's job. A `local` host name still counts, so a compose service host resets.

**Warning: with `follow = "stack"` kitt wipes the local database whenever the stack passes to another lane.** `follow` is `"stack"` or `"manual"` and defaults to `"stack"` in single mode and `"manual"` in parallel mode, where no lane takes the stack from another. With `"stack"`, every start that takes the stack (`focus`, `up`, `emu`, `phone`, `claim`, `proof begin`, `new --up`) puts the database right after the old lane's servers stopped and before the new lane's start:

- the owner is another lane, or none: `use` for the new lane (the database is started first if it is down);
- the owner is this lane and migrations are pending: `supabase migration up --local`, nothing wiped;
- the owner is this lane and nothing is pending: nothing.

A reset or seed that fails aborts the start with its error: apps never start against a half-reset database.

`kitt proof begin` resets this lane's database every time, so a proof starts from the seeded state, unless you pass `--keep-db` (then the database is left as it is, whatever `follow` says). `kitt claim --reset` forces a reset for the lane. A `command` database may name `reset = "..."` and `dump = "... {dump}"` (the path kitt gives it).

A repo whose migrations do not replay from scratch (a squashed baseline, with the folded files still in the folder) can set `reset = "..."` under `kind = "supabase"`. That line runs, from `dir`, in place of `supabase db reset --local`; the owner record, the non-local refusal, the data dump and the seed lines are the same, and `up`, `down`, `status` and `env` stay the Supabase CLI's. When a driver or a line fails, the error carries the last five non-empty lines of its output (where the cause is printed), with the database's values shown as `{db:KEY}`.

Before the first destructive reset in a repo, kitt dumps the data (no schema) to `db-dumps/<repo>-<UTC time>.sql` in kitt's own folder, never in the repo, readable by you only, and prints the path. That is the one dump: it holds what people made by hand before kitt managed the database. Later resets do not dump again. `kitt db status` prints the path while the file exists. A dump that fails stops the reset. `snapshot = false` in `[db]` turns the dump off.

## Proof

```
kitt proof begin             # takes the emulator (and the stack, in single mode), loads the lane's app, prints the repo's guide
kitt proof shot "one section, no header"
kitt proof end --pass        # or --fail --note "..."
kitt proof open              # the ticket's newest proof sheet, else the run's page: verdict, note, shots in order (--run: always the page)
```

Proofs are kept under kitt's own folder (`%APPDATA%\kitt\proofs`), outside the repo. A proof goes stale when the lane gets a new commit.

## Single stack

With `[stack] mode = "single"` a repo runs one lane's servers at a time, and the emulator shows that lane. A lease, kept in kitt's folder, says which lane holds the stack, since when and why.

- `kitt focus`, `kitt up`, `kitt emu` and `kitt phone` take a **soft** lease: the lane that had the stack is stopped (its dev tab closed, its stop lines run, its phone Metro stopped, anything still on its ports killed) and the new lane's servers start.
- A takeover waits ten seconds for each of the old lane's ports to fall quiet, then kills whatever still listens there, a server you started by hand included.
- `kitt proof begin` and `kitt claim` take a **hard** lease, and the emulator with it. Another lane's `focus`, `up`, `emu` or `phone` fails naming the holder; `claim` and `proof begin` wait for it (`--wait 10m`) first. `--force` on `focus`, `emu`, `claim` or `new --up` takes it anyway, a person's call. In the dashboard the dialog of `enter`, `n` and `b` then offers it as a choice of its own, "take over the stack", naming whose test that ends; it is never the one the dialog starts on. `kitt proof end` and `kitt release` make it soft again; `kitt release --down` also stops the servers.
- A hard lease lapses when the session that took it ends, or when it is not renewed for `lease_ttl` (each `kitt proof shot`, `claim` or `up` of the holder renews it). `kitt down` and `kitt rm` give up the lane's lease, and `kitt rm` the emulator too.

```
kitt claim --wait 10m --reason "maestro login flow"   # an agent's test that is not a proof
kitt who                                              # who holds each repo's stack and the emulator
kitt release                                          # done: the stack stays up, another lane may take it
```

`kitt ls` shows the lease above the lanes, the dashboard marks the holder with ⚿. The single mode needs herdr: kitt starts servers only in herdr panes, and stops only what it can find.

On Windows kitt finds the session that holds a lease through a process snapshot and what listens on a port through `netstat -ano`, as `ps` and `lsof` do elsewhere.

[docs/single-mode.md](docs/single-mode.md) describes the lease, the takeover and `env_out` as the code has them, and their limits.
## herdr app

kitt works with the herdr TUI and with the [herdr app](https://herdr.dev) (`herdr-app`, with herdr-core's `hc`), the same commands for both. In the TUI a lane is a workspace; in the app it is a **space** named after the lane, its folder the lane's worktree. The app's sidebar nests a worktree's space under the space of its main checkout, as the TUI lists a repo's lanes under it; kitt opens that repo space (unnamed, so the app calls it after the repo) before the first lane of a repo. Its agent runs in a tab of its own (`claude`, a second one `claude 2`), its dev servers side by side in the `dev` tab, `kitt rm` closes the space, `kitt dash --workspace` opens a space `kitt` running the dashboard.

Which one kitt drives, first that says:

1. `--herdr=app|tui|auto` before the command: `kitt --herdr=app ls --json`
2. `KITT_HERDR=app|tui|auto`
3. `kitt herdr use app|tui|auto`, kept in kitt's config
4. auto: the one kitt runs inside (`HC_TERMINAL_ID` for the app, `HERDR_PANE_ID` for the TUI), else the app when `herdr-app status` answers, else the TUI when its server answers, else none

`kitt herdr` says which one is used and why; `kitt doctor` checks both.

In the app, a dev server is started as `kitt run-env <file>`: the app takes no environment for a terminal, so kitt writes the server's env to a file only you can read and deletes it as it starts. An agent is prompted with `hc send` once it reports that it is up.

For scripts and mods nothing asks on stdin: `kitt ls --all --json` (with each lane's `Space`, its `Servers` `[{app, port, up, shared}]`, what the dashboard shows: `Issue`, `Ticket`, `Title`, `Touched`, `IsMain`, `Install`, its `AgentKind`, and `Blocked`, another lane's hard lease that only `--force` gets past), `kitt repo list --json` (`[{name, path, agent}]`), `kitt backlog --repo r --json`, `kitt focus <lane> --blank|--agent|--prompt t|--no-up [--with k] [--force]`, `kitt new <x> --blank|--prompt t [--up] [--with k]`, `kitt rm <lane>`.

### The dashboard in the app

```
kitt herdr install        # once, and again after updating kitt
```

puts kitt into the herdr app: a **kitt** button left of the tab bar (on a Mac with the sidebar folded, clear of the traffic lights) swaps the terminals for the lanes board and back, `ctrl-shift-j` does the same from anywhere, and the palette has *kitt: lanes*, *kitt: new lane* and *kitt: settings*. The board shows each repo's lanes (agent, git, PR, proof, servers, emulator and phone), the open PRs without a lane, and what needs you (the button counts it, a toast says it); enter opens a row's menu, its keys run directly, `n` starts a lane, `b` picks one from the backlog, `,` opens Settings, which edit the repo's `kitt.toml` (as text: comments stay) and test the setup. Picking a tab or a space goes back to the terminals.

What it installs, all of it from this binary: the mods `kitt` and `kitt-sidebar` in `~/.config/herdr-app/mods`, and in the layout the app shows three nodes of kitt's own: the button, the board and the sidebar's list. The app's own layouts are read-only, so `main` is duplicated as `main-kitt` first (as *Duplicate layout* would) and the window switches to it; a layout of your own is changed in place, with a backup in `.kitt-backup`. `kitt herdr install --no-layout` leaves the layouts alone (then the board opens as a tab and the sidebar stays the app's), `--dry-run` says what it would do, and `kitt herdr uninstall` takes it all out again.

**One list in the sidebar.** Instead of the app's two lists, spaces and agents, there is one: on top the pinned agents (made for the main chats that lead a repo's lanes; without a pin that part is not there), under them the spaces, worktrees under their checkout, each with its agents and its tabs. Hover an agent and click the pin to pin or unpin it; the app keeps the pin with the terminal, so it is there after a restart. `kitt main` pins the main chat when it takes the lead; take the pin off and it stays off. A lane shows its pull request in the colour of its own state (red: conflicts or failing checks, yellow: checks run or changes are requested, green: nothing in the way, grey: a draft or closed, purple: merged), whatever its agent does, and a click opens it; that comes from `kitt serve`, and without it the list is the same without pull requests. A space folds with the arrow on its row, *1 needs you* goes to the agent that asks, and `alt-down` and `alt-up` follow the list's order.

A lane kitt makes with an agent has only the agent's tab: the empty shell its space came with closes once the agent is up, unless something runs in it. When the agent ends, its tab is a shell. A lane without an agent keeps its shell, and so does a space that was there before.

`kitt herdr install --no-sidebar` keeps the app's own lists, also in later installs, until `--sidebar`. They stay in the layout either way, hidden while kitt's list shows, and `kitt herdr uninstall` shows them again. A sidebar you built yourself is left as it is.

The board draws what `kitt serve` writes to `view.json` and runs what it offers through `kitt act`; kitt decides, the mod only shows (docs/principles.md, the contract in docs/contract.md). The board starts `kitt serve` when it is not running; `kitt serve --status` and `--stop` say and end it.

## pr-watch

One line above the prompt, shown when there is something to act on, and always in a lane with a ticket:

```
◆ ENG-12  ● PR #380 checks running 2/5   ● 3 uncommitted c: Commit   ↓ 2 behind main b: Rebase & push h: Hide      Open
◆ ENG-12  ✓ PR #380 merged   m: Switch to main      Open
```

It wraps where the window is narrow. Titles, every single check and the files a rebase would stop at are in the full view: **Open** at the right, or `/pr-watch`.

A key runs its fixed steps itself, without a turn, and leaves Claude a note of what it did. While it runs, the band says what it is doing; during `kitt check`, the line the check last wrote. The one thing it needs a model for, a commit message or a PR's title and body, it asks of a fork of the session, which answers with text alone.

When the usual case does not hold (a refused push, a failing check, a commit that is rejected, a secret or unrelated changes the fork will not commit as one), the band says in one line what failed, with two keys: `r` resolves it with Claude, `n` cancels. Cancel sends nothing. Resolving sends what the key stands for ("Push this branch and open a PR."), with the reason attached where only Claude reads it; Claude says in a line what went wrong and does the rest, through the mod's tools. The pane shows the whole reason. While a turn is running a key does nothing but say so.

Two keys go to Claude from the start, because that is what they are for: handing over a failing log, and a rebase the check already found conflicts in, since which side wins differs every time. For that rebase a line in the transcript names the files first.

| Shown | Key | What happens |
|---|---|---|
| the ticket and the PR, their numbers hyperlinks, and one status: the ticket's until there is a PR, then its checks, then merged; always there in a lane with a ticket or a proof | the terminal's own click on a link (often ctrl+click) | opens the ticket or the PR where the repo's tracker is, GitHub or Linear |
| the lane's proof, when it has one | `v` | opens the newest sheet, else the last run's page |
| failed checks, under the line: the step and its log lines | `1` `2` `x` | retry failed jobs · hand the log to Claude · hide them |
| uncommitted work | `c` | commits everything with the message the repo asks for, written by the fork; no push |
| commits not pushed, no PR yet | `p` | runs `kitt check`, rebases if behind and clean, pushes, opens the PR the fork wrote; in a repo without a kitt.toml no checks are run, and the PR says so |
| commits not pushed, PR open | `p` | pushes (done by the mod; Claude is told); a refused push goes to Claude, who reads what the remote holds |
| behind the default branch | `b` | the branch is rebased onto the default branch and then pushed to its own remote branch, ready for a PR: done by the mod when the tree is clean and the check found no conflicts, otherwise Claude calls `rebase_and_push`, rebases by hand on conflicts and asks where a conflict is not clear |
| the PR is merged | `m` | switches to the default branch, brought up to date (done by the mod; Claude is told) |

**Merging is yours.** No key and no tool merges. When Claude runs `gh pr merge` anyway, the call is held and you are asked; anything but "Merge" refuses it.

**Auto-rebase** is an option of the plugin, off by default (`/plugin`, kitt, configure). On, a branch with an open PR that falls behind is rebased and pushed without a key press, as long as the tree is clean and the rebase has no conflicts.

The tools, as Claude sees them:

- `mcp__kitt__commit` `{ subject, body?, paths? }`: stages and commits. Refuses on the default branch. Never pushes.
- `mcp__kitt__push` `{ force_with_lease? }`: pushes. A refused push answers with the commits the remote holds; forcing then overwrites exactly those.
- `mcp__kitt__rebase_and_push`: rebases onto the default branch and pushes with lease. A conflicting rebase is undone and answered with the files.

The branch name sits at the end of the hint line. `/pr-watch` opens the full view of the PR, with the lane's ticket and proof. Keys work once the band has focus (click it, or ctrl+x tab).

### In opencode

`plugin/pr-watch/opencode` brings the band, its keys (`ctrl+x` then `i` commit, `p` push, `o` rebase, `w` the PR) and the tools (`pr_watch_commit`, `pr_watch_push`, `pr_watch_rebase_and_push`) to opencode. It comes with kitt and is not published as a package; see [opencode](#opencode) for how it gets there. Its merge guard is weaker than the mod's: merging is held by opencode's own permission prompt, and that prompt offers "always".

## opencode

A lane's agent can be [opencode](https://opencode.ai) instead of Claude Code: `kitt new 412 --with opencode`, `kitt focus <lane> --with opencode`, `[agent] kind = "opencode"` for a repo, or tab in the open dialog of `kitt dash` and of the app's dashboard. Both herdrs start it, prompt it and show its state.

kitt starts opencode with `OPENCODE_CONFIG_DIR` set to `opencode/` in kitt's folder. kitt writes two plugins there from its own binary:

- **pr-watch**: the band, its keys and its tools, as above.
- **kitt-status**: what opencode is doing (working, needs you, idle), for the herdr app. The app knows an agent by the status its program reports with OSC 7501, an escape sequence written to the terminal. Claude Code sends it itself; opencode does not, so this plugin sends it from opencode's events. It keeps quiet in the herdr TUI, which has its own plugin for this (`herdr integration install opencode`; `kitt doctor` says when it is missing).

Nothing goes into the worktree or into opencode's own config, and nothing is downloaded: opencode installs `@opencode-ai/plugin` there itself. In the TUI an opencode agent gets a tab of its own, made with that environment.

For opencode sessions outside lanes, `kitt opencode install` puts both plugins into `~/.config/opencode/kitt/` and adds them to the `plugin` lists of `opencode.json` and `tui.json`. Everything else in those files stays, and the first install keeps a `.kitt-backup` of each. `kitt opencode uninstall` takes them out again, and `kitt opencode` says what is where.

The Claude Code plugin is one folder, `plugin/`, and the marketplace installs all of it. pr-watch's code sits in it for both hosts:

```
plugin/
  .claude-plugin/  the manifest: the plugin kitt, its option autoRebase
  skills/lane/     the lane skill (kitt:lane)
  skills/main/     the main chat (/kitt:main)
  skills/factory/  the cloud scheduled task's skill: a ticket number to a pull request (docs/cloud-plugin.md)
  skills/factory-setup/  sets that task up with the person (/kitt:factory-setup), and Linear's button; holds its prompt
  agents/          the prover agent (kitt:prover)
  hooks/           the Claude Code mod: pr-watch's band, keys and tools
  tests/           the mod's tests, for `claude plugin test plugin`
  pr-watch/
    core/          the git and gh steps and the reading of checks, with nothing of a host in them
    types/         the types both share, and the mod's state
    opencode/      the same band, keys and tools as an opencode plugin
    embed.go       what the kitt binary carries for opencode: opencode/, core/ and types/
```

Both hosts import `core/` and `types/` by relative path, and both installs keep those paths: Claude Code copies the whole plugin folder, and kitt writes the embedded files at the same places beside each other. There is no copy to keep in step.

## Tickets in the cloud

`kitt cloud KITT-42` starts a Claude scheduled task that implements the ticket in the cloud, without your machine, and prints the link to its session. The run ends with a pull request, pictures and a test card on the ticket. Merging stays with you. It works for repos on GitHub with their tickets in Linear and a `kitt.toml`.

1. Add kitt to your claude.ai account: at [Plugins](https://claude.ai/customize/plugins), **Add**, **Add marketplace**, `cephalofoil/kitt`, then add the plugin **kitt**. The install on your machine does not reach the cloud.
2. Type `/kitt:factory-setup` in Claude Code, in the repo. It checks what a run needs, says what is missing, creates the task once you agree, and leads you through the API trigger on the website. For a project with a database or an api it also helps with [`[cloud]`](#kitttoml) and the environment, and tries the stack before the first ticket.
3. Type `kitt cloud login` in a terminal: it asks for the trigger's address and, without showing it, its token, and keeps both in kitt's own folder.

When a lane, an open pull request or a run started in the last two hours has the ticket already, kitt says so and starts nothing. After a comment on the ticket, `kitt cloud KITT-42 --again` lets a new run go on with its pull request. `--open` opens the session in the browser. A button in Linear can start the run too: `/kitt:factory-setup linear` sets it up ([From Linear](#a-cloud-run)).

How it works, how to call it and what to do when it fails: [docs/cloud-plugin.md](docs/cloud-plugin.md).

## Development

`kitt check` in a lane of this repo runs what CI runs, and the two suites CI does not have; `kitt test` runs the tests alone. The lines are in [kitt.toml](kitt.toml). Two things only CI covers: Go's race detector and the version check below.

CI runs gofmt, `go vet` (also for Windows and macOS) and `go test -race` on the CLI, its tests on Windows as well, and the typecheck and tests of `plugin/pr-watch/opencode`. The Claude Code plugin's tests run only through `claude plugin test plugin`, not in CI. A change to `plugin/` needs a new `version` in its `plugin.json`, or installs never pick it up; CI checks that.

## License

[MIT](LICENSE), except `herdr-app/mods/kitt-sidebar`: it contains code from the Herdr desktop app and is under the Apache License 2.0 ([NOTICE](herdr-app/mods/kitt-sidebar/NOTICE), [license](herdr-app/mods/kitt-sidebar/LICENSE-APACHE-2.0.txt)).
