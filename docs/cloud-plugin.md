# kitt in a cloud scheduled task

`kitt cloud KITT-42` starts a Claude scheduled task with a ticket number. In a fresh cloud session with a clone of the repo, the skill `kitt:factory` reads the ticket, implements it by the repo's own rules (`CLAUDE.md`, `kitt.toml`), and ends with a pull request with pictures and a test card on the ticket. Merging stays with a person.

The session has no `~/.claude` of yours: kitt reaches it only as a plugin of the claude.ai account the task belongs to. That is the same `kitt` as on your machine, from the same marketplace. The `kitt` program is not in the cloud: a session is a machine of its own, so lanes, ports and the emulator have nothing to do there.

Without a ticket number the skill only diagnoses, and changes nothing: whether it arrived and, for a project with `[cloud]`, whether its stack runs there ([below](#a-project-with-a-database-or-an-api)).

## Set it up

**Type `/kitt:factory-setup` in Claude Code, in the repo.** It checks the repo, your account, GitHub and Linear, says what is missing, creates the scheduled task once you agree, leads you through the rest on the website, and makes a trial run if you want one. The rest of this page is what it does, to look up or to do by hand.

### kitt in your claude.ai account

What `/plugin install` puts on your machine does not reach the cloud. At [Claude → Plugins](https://claude.ai/customize/plugins):

1. **Add**, **Add marketplace**, `cephalofoil/kitt`
2. open **kitt** there and **Add** it
3. **Add**, **Manage marketplaces**: turn on **Sync automatically** for it

Updates then arrive by themselves with every new version on `master`: version 0.9.0 was in the account seven seconds after its merge. Without automatic sync, **Check for updates** fetches one. A run takes the version that is there when it starts, and names it in its pull request.

Your own Claude Code sees the account's copy too, as `kitt@synced`, and does not load it while `kitt@wikon` is installed: of two plugins with one name only one loads.

A `kitt-cloud` in the account is the uploaded package of before. Nothing uses it any more; remove it on the same page, after changing the prompt of a task that still names `kitt-cloud:factory`.

### What the repo needs

- A `kitt.toml` on the default branch with `[tracker] kind = "linear"`, its `team`, and its `setup` and `checks`: `/kitt:setup` writes one.
- A default branch that GitHub protects, also against you: a run pushes with your access, so a rule you can bypass does not stop it.
- A CI that runs the tests on pull requests, best as a required check.

The last two are the independent control. The skill promises not to push to the default branch and not to weaken a test; only GitHub and the CI can enforce it.

### The scheduled task

At [Claude → Scheduled Tasks](https://claude.ai/code/routines): one repo, the Linear connector and no other, no schedule, an API trigger. Claude Code can create the task, but not the API trigger and its token: those exist only on the website. Without a `[cloud]` section the environment needs no setup script, and the default network access (limited, with package managers) is enough: Chrome is there, and Linear's uploads go to `storage.googleapis.com`, which it allows.

The prompt is the text of [task-prompt.txt](../plugin/skills/factory-setup/task-prompt.txt), unchanged. It has to name the `routine-fire-payload` block: without that the payload is only text to the run.

## A project with a database or an api

`[cloud]` in `kitt.toml` says how the project runs in a cloud session. On your machine it changes nothing. A repo without it runs as before.

```toml
[cloud]
install = ["docker pull postgres:17"]                # what the machine lacks: a CLI, images
start = ["docker compose up -d"]                     # database, api; each line returns, and may run twice
ready = ["curl -fsS http://localhost:8000/health"]   # has to exit 0 before the run goes on
stop = ["docker compose down"]
stack_wait = "15m"                                   # start and ready together; default 10m
checks_wait = "25m"                                  # for the pull request's checks; default 10m

[[app]]
name = "mobile"
cloud_dev = "bunx expo start --web --port {port}"    # in place of dev, only in the cloud
```

- The lines run one after the other through `sh -c` in the repo's root. `{port:<app>}` (an `[[app]]` of the file with a `port`: its base port), `{root}` and `{base}` are filled; a bare `{port}` and `{db:KEY}` are not, and `install` takes no placeholder.
- `ready` is asked every few seconds until it exits 0 or the time is up, and a try that hangs is broken off, the first after 30 seconds. So a plain `curl` will do.
- A run starts the stack only for a ticket that needs it: for a look in the browser, or for a check that needs the database. It starts Docker's daemon when there is one and it does not run.
- The test account, the way to sign in, and any switches or headers Chrome needs stand in `[proof] guide`.
- `kitt config test` says what is wrong with the section.

**When the stack does not start,** the ticket is built all the same. The card and the pull request say what nobody looked at and which command failed; a check that needed the stack is `not run`, which makes the result `RED`.

**The environment.** `install` becomes the setup script of an environment of the project's own ([setup-script.sh](../plugin/skills/factory-setup/setup-script.sh)); `Default` stays as it is. By [the docs](https://code.claude.com/docs/en/cloud-environments) an environment keeps files and pulled images, but no running program, when the script takes less than about five minutes, for about two days; a session has about 4 CPUs, 16 GB of memory and 30 GB of disk. Only the website can create one; `/kitt:factory-setup` writes the script and leads through it. Without it, or after a change of `install`, a run installs by itself and says so: slower, not broken. No keys go into an environment: everyone who uses it can read them.

**Try it before the first ticket.** A run without a ticket number (**Run now** on the task's page, or `/kitt:factory-setup`) starts the stack, signs in, takes a picture, and ends with `KITT STACK DIAGNOSIS`: the times, what failed, and where to put it right. It pushes nothing and writes on no ticket.

## Run it

Once, in a terminal of your own, in the repo:

```bash
kitt cloud login     # asks for the task's Fire URL and, without showing it, the token
```

Then, for a ticket:

```bash
kitt cloud KITT-42             # starts the run and prints the link to its session
kitt cloud KITT-42 --again     # once more, such as after a comment on the ticket
kitt cloud KITT-42 --open      # and open the session in the browser
```

It works in any folder: the ticket's team picks the registered repo whose `kitt.toml` has it as `[tracker] team`. When several do, the one you are in is taken, else `--repo` says which. Linear's own button can run it as well, and `/kitt:factory-setup linear` sets it up: [From Linear](../README.md#a-cloud-run).

**The second start.** kitt starts nothing and says why when a lane on your machine has the ticket, a pull request for it is open, or it started a run for it in the last two hours. `--again` starts one all the same. That is the normal way to go on: write what should change as a comment on the ticket and start it `--again`. The run reads what was commented since, works on the open pull request and edits the card that is there; it does not watch its pull request afterwards. Let the first run end before that: two on one branch get in each other's way. The token only starts runs, so kitt cannot ask whether one is still going, and it does not know of a run started on the website or another machine until its pull request is open.

**What is checked first.** The ticket is one of the repo's team, Linear has it and it is not done (this needs kitt's Linear key; without one kitt says that it did not look), and the `kitt.toml` on GitHub's default branch, which is the one the run reads, names Linear and the team.

**What kitt keeps.** The task's id and its token lie in kitt's own folder, `cloud/<repo>.json`, readable by you alone. Not in `kitt.toml`: the task belongs to one person's account, and everyone who works on the repo has their own. Both are replaced together by another `kitt cloud login`, which takes the token only from a person typing in a terminal. kitt sends it to `api.anthropic.com` and nowhere else, and never prints it; `kitt cloud` shows the task and where the file is. With the token somebody can start runs on your account, nothing else. **Generate token** on the task's page makes the old one invalid.

Another program can call the Fire URL itself ([the API](https://platform.claude.com/docs/en/api/claude-code/routines-fire)), with one ticket number as `text`. Anything else in it ends in `BLOCKED` with nothing changed.

## Where the pictures are

- **Pull request:** GitHub's API takes no uploads, so they are pushed to the branch `kitt-pictures`, which holds nothing else, and linked by commit. In a private repo everyone who is signed in and may read the repo sees them; an e-mail notification does not show them. Deleting that branch breaks the pictures of old pull requests. A service that deploys every branch should skip it.
- **Ticket:** uploaded to Linear through the connector.

A public repo's pull request names the ticket by its number alone, without a link: the tracker is not public. Its pictures are public like the rest of the repo.

## What a run promises

- All checks run once more on the branch's last commit; the pull request and the card name that commit. A picture that shows an older state of what changed is taken again.
- After two rounds of corrections a run stops trying: what is still red then ends as `RED`, in a draft that says so in its first line.
- When it changed an existing test, a check in `kitt.toml` or the CI because the ticket asked for it, the card says so.
- The pull request names the plugin's version and links the session.

## When it fails

When `kitt cloud` itself says no, it says what to do: the token does not fit the task (generate one, `kitt cloud login`), the task is paused (turn it on on its page), the limit of starts is reached (when to try again). When no answer came, the run may have started all the same: look at [claude.ai/code](https://claude.ai/code) first.

| In the session's log | What failed |
| -- | -- |
| the skill is not listed, the Skill tool does not know it | the installation: is the plugin on in the account the task runs as? |
| the skill is listed, the call fails or `BLOCKED` names a path or a file | the skill or the plugin's version |
| the diagnosis is all there is | no ticket number reached the skill: does the prompt name the `routine-fire-payload` block, and has the call a `text`? |
| `BLOCKED` at the ticket | the Linear connector is not on the task, or `[tracker] team` in `kitt.toml` is another team |
| `KITT STACK DIAGNOSIS` says `FAILED`, or the result's `stack` line says `not ready` | the project's stack: the line names the command and the reason |
| the report says `OK`, an error names a hook | a hook: kitt's own only watch the branch and hold back a merge |

A cloud environment can have hooks of its own: in the first diagnosis run a stop hook asked for an unpushed commit to be pushed.

The plugin's other skills, its agent and the tools of its hooks module are in the session as well. They do not get in the way: in the run checked for this, none was used, and the hooks printed no error and woke no session after its end. The skill tells the run to leave them alone, because `mcp__kitt__rebase_and_push` force-pushes.

A skill copied into the repo or into `~/.claude/skills` proves only that a copy works. The report names one under `other copies` and is then `BLOCKED`.
