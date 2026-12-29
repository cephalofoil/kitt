# The button in Linear: a click starts the cloud run

On a ticket in Linear's desktop app, **Open in → Custom script** starts `kitt cloud <ticket> --open`: a terminal window shows the session's link or why nothing was started, and the session opens in the browser. Linear starts kitt itself; there is no script to install.

You check, write one file and explain; switching it on and clicking is for the person. The rules at the top of the skill hold here too: never read or show the token or the file it is in, and write nothing before a yes.

**Every click on a ticket whose cloud runs are set up starts a real run**: a branch, a pull request, a card, and usage. Never make one yourself to try the button, and never run `kitt cloud <ticket>` for it.

Windows is tried. **On macOS nobody has tried it yet**: the steps come from kitt's and Linear's code. Tell a person on a Mac so before you begin. Linux has no steps here.

## 1. Check

None of these starts anything:

```bash
kitt cloud --help      # prints its usage, as an error: that is fine
kitt repo list         # the registered repos, and which kitt.toml each one uses
kitt cloud             # in the repo, or with --repo <name>: its task, and where the token is kept
```

| What | When it is not so |
|---|---|
| The usage names `--open` | this machine's kitt is too old: build it anew from an up-to-date checkout of https://github.com/cephalofoil/kitt (its README, "Install"), after a yes. Not before: an older one refuses every click |
| The repo is registered | `kitt repo add` in the repo |
| Its `kitt.toml` has `[tracker] kind = "linear"` and the right `team`, the letters before the number in its tickets, here and on GitHub (`git fetch origin`, `git show origin/<default branch>:kitt.toml`) | `/kitt:setup` |
| `kitt cloud` names the task | cloud runs are not set up here. No task yet: go through the skill from step 1 first. There is one: the person types `kitt cloud login` in a terminal of their own (step 4 of the skill) |
| No other registered repo has the same `team` (look into each `kitt.toml` that `kitt repo list` names) | see "Two repos with one team" below |

**Where kitt is:** `(Get-Command kitt -All).Source` in PowerShell, `which -a kitt` on macOS. Of several take the first, and make sure that this file is the one that knows `--open`. On Windows it has to be an `.exe` (or a `.ps1`): Linear refuses a `.cmd` or `.bat`. When there is only such a wrapper, use the `.exe` it calls.

## 2. Write the file

`~/.linear/coding-tools.json`, on Windows `C:\Users\<name>\.linear\coding-tools.json`. Read it first; it may not exist.

```json
{
  "openIssue": {
    "path": "<the full path to kitt>",
    "args": ["cloud", "{{issue.identifier}}", "--open"]
  }
}
```

`path` is the file found in step 1, with `/` on Windows too (`C:/Users/<name>/.local/bin/kitt.exe`); a `\` would have to be doubled. It has to be absolute; only a leading `~/` is filled in, no variable.

- **No file:** show what you will write and where, and write it after a yes.
- **A file is there: only `openIssue` changes, everything else stays as it is**, such as `openWorktree` or keys you do not know.
  - `openIssue` already does this with the right path: write nothing, go on.
  - It is Linear's example (`/bin/echo`), or it is missing: show the new entry and ask for the yes.
  - It is something of the person's own, or kitt's button for a lane (`kitt-linear`): **show it and say that it would be gone.** Linear has one entry for tickets, so it is one or the other. Replace it only when they choose that.
  - It is not valid JSON: show where, and mend it with the person. Do not write it anew.

For a file that is there, first copy it to `coding-tools.json.kitt-backup` beside it (when that name is taken, add the date), and say so. Then replace the one entry with the Edit tool, as a whole, not merged with the old one. Do not write the file through PowerShell: 5.1 can put a mark (BOM) in front, and Linear then calls the JSON invalid. Read it again afterwards: valid JSON, and beside `openIssue` nothing differs from the copy.

Linear reads the file at every click; it needs no restart.

## 3. Switch it on, in Linear

The person, in Linear's **desktop app** (the website cannot start a program): **Settings → Code & reviews → Configure coding tools**, and there turn on **Custom script**.

## 4. A click that starts nothing

First a click that kitt is sure to refuse. It proves the whole way: Linear, the file, kitt. Look for a ticket, in this order:

1. of a registered repo with a Linear `team` of its own for which `kitt cloud --repo <name>` says "not set up": the window says so too
2. of a Linear team that no registered repo has: the window says "no registered repo has the Linear team …"

When `args` holds a `--repo`, any ticket of another team will do; the window says that it is not a ticket of that repo.

**There is neither:** say so before anyone clicks. A finished ticket is the next best, when `kitt tracker` in the repo shows a token: kitt asks Linear and refuses it. If Linear does not answer at that moment, a run starts; it finds the ticket finished and stops, but it counts. The person decides whether to click there, or to go on to the real one.

Tell the person which ticket, and then:

1. open it in the desktop app, and choose **Open in → Custom script** in its menu `⋯` (or press `W`, then `O`)
2. Linear asks for a folder: any will do, such as the one the repos are in. kitt goes by the ticket's team, not by the folder
3. a terminal window opens; its text is the answer. On Windows it stays open until it is closed

Linear itself can move a ticket to "started" and assign it when it is opened this way (**Move issue to started status**, on the same settings page). Holding Alt, on a Mac Option, during the click leaves the ticket as it is.

Have the person say what the window shows. The expected refusal means that the button works.

## 5. The first real one

Offer it, do not press for it. Say again that it is a real run. After a yes the person picks an open ticket that is really to be built, and clicks. The window shows `started`, the ticket and the link, and the browser opens the session. A second click on the same ticket starts nothing and shows what is under way.

Not wanted now: then say that the way to kitt is proven and a real start is not.

## When it does not work

Ask for the exact words, in Linear or in the window.

| What the person sees | What it is |
|---|---|
| no **Custom script** in the menu | not switched on (step 3), or Linear is open in the browser |
| "Custom script is not configured" | the file is not in `.linear` in the person's own home folder, is named otherwise (`coding-tools.json.txt`), or has no `openIssue` |
| "first time running a custom script", or a window that only repeats the ticket and "triggered with example config" | Linear's example is in the file: step 2 |
| "Invalid JSON" | a comma, a single `\` in `path`, or a BOM at the start: write the same text again with the Write tool |
| "must be absolute", "Could not access the custom command path", "must point to a file" | `path` is wrong: find kitt again as in step 1 |
| "can't start a custom .cmd or .bat file", "isn't an .exe file" | Windows: `path` has to name the `.exe` |
| "is not executable" | macOS: `chmod +x` on that file |
| "kitt cloud has no such option", "unknown command" | `path` leads to an old kitt: step 1 |
| "no registered repo has the Linear team …" | `kitt repo add` in the repo, or its `kitt.toml` has no `[tracker]` or another `team` |
| "several registered repos have the Linear team …" | two repos with one team, below |
| "cloud runs are not set up for …" | expected in step 4. Otherwise the person types the `kitt cloud login` it names; without a task, the skill from step 1 |
| "may be under way already" | a lane, a pull request or a run of the last two hours has the ticket. To go on all the same, in a terminal: the line with `--again` from the window |
| the link is there, the browser stayed closed | the run is going: open the link from the window |

Everything else kitt refuses, it says with what to do.

**Two repos with one team.** kitt cannot tell which one a ticket means. `"args": ["cloud", "{{issue.identifier}}", "--open", "--repo", "<name>"]` settles it, but for every click: the button then serves that one repo, and tickets of other teams are refused. Without it, the folder decides: the person gives Linear the folder of the repo that is meant, and in any other folder kitt starts nothing and says why. Say both and let the person choose.
