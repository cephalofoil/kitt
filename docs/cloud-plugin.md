# kitt in a cloud scheduled task

An API call with a ticket number starts a Claude scheduled task. In a fresh cloud session with a clone of the repo, the skill `kitt:factory` reads the ticket, implements it by the repo's own rules (`CLAUDE.md`, `kitt.toml`), and ends with a pull request with pictures and a test card on the ticket. Merging stays with a person.

The session has no `~/.claude` of yours: kitt reaches it only as a plugin of the claude.ai account the task belongs to. That is the same `kitt` as on your machine, from the same marketplace. The `kitt` program is not in the cloud: a session is a machine of its own, so lanes, ports and the emulator have nothing to do there.

Without a ticket number the skill only diagnoses whether it arrived, and changes nothing.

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

At [Claude → Scheduled Tasks](https://claude.ai/code/routines): one repo, the Linear connector and no other, no schedule, an API trigger. Claude Code can create the task, but not the API trigger and its token: those exist only on the website. The environment needs no setup script, and the default network access (limited, with package managers) is enough: Chrome is there, and Linear's uploads go to `storage.googleapis.com`, which it allows.

The prompt is the text of [task-prompt.txt](../plugin/skills/factory-setup/task-prompt.txt), unchanged. It has to name the `routine-fire-payload` block: without that the payload is only text to the run.

## Run it

```bash
curl -X POST "https://api.anthropic.com/v1/claude_code/routines/$KITT_TASK/fire" \
  -H "Authorization: Bearer $KITT_TASK_TOKEN" \
  -H "anthropic-version: 2023-06-01" \
  -H "anthropic-beta: experimental-cc-routine-2026-04-01" \
  -H "Content-Type: application/json" -d '{"text": "KITT-42"}'
```

The token is shown once; keep it out of chats and the repo. The answer names the session. The same call again continues the ticket: it reads what was commented since, works on the open pull request and edits the card that is there. Wait for the first run to end before that. A run does not watch its pull request afterwards: write what should change as a comment on the ticket and call again.

Anything but one ticket number as `text` ends in `BLOCKED` with nothing changed.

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

| In the session's log | What failed |
| -- | -- |
| the skill is not listed, the Skill tool does not know it | the installation: is the plugin on in the account the task runs as? |
| the skill is listed, the call fails or `BLOCKED` names a path or a file | the skill or the plugin's version |
| the diagnosis is all there is | no ticket number reached the skill: does the prompt name the `routine-fire-payload` block, and has the call a `text`? |
| `BLOCKED` at the ticket | the Linear connector is not on the task, or `[tracker] team` in `kitt.toml` is another team |
| the report says `OK`, an error names a hook | a hook: kitt's own only watch the branch and hold back a merge |

A cloud environment can have hooks of its own: in the first diagnosis run a stop hook asked for an unpushed commit to be pushed.

The plugin's other skills, its agent and the tools of its hooks module are in the session as well. They do not get in the way: in the run checked for this, none was used, and the hooks printed no error and woke no session after its end. The skill tells the run to leave them alone, because `mcp__kitt__rebase_and_push` force-pushes.

A skill copied into the repo or into `~/.claude/skills` proves only that a copy works. The report names one under `other copies` and is then `BLOCKED`.
