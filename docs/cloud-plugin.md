# kitt in a cloud scheduled task

A Claude scheduled task starts a fresh cloud session with a clone of a repo. It has no `~/.claude` of yours: kitt reaches it only as a plugin of the claude.ai account the task belongs to. `kitt-cloud` is that plugin, cut from `plugin/`: the `factory` skill, without the hooks, the prover and the lane skills. For now the skill only diagnoses whether it arrived.

## Build and upload

```bash
go run ./cmd/cloudpack ../kitt-cloud      # the plugin's folder, and ../kitt-cloud.zip beside it
claude plugin validate ../kitt-cloud
```

It prints the package's version, the plugin's own with a hash of the content: that is what a run has to report. Upload the zip at [Claude → Plugins](https://claude.ai/customize/plugins), or ask Claude Code to save the folder to your account, and turn it on there.

The package is named `kitt-cloud` because an account can hold `kitt` as well (from the marketplace), and of two plugins with one name only one loads. Your own Claude Code loads it too, as `kitt-cloud@synced`; `claude plugin disable kitt-cloud@synced` turns off that copy alone.

## The scheduled task

At [Claude → Scheduled Tasks](https://claude.ai/code/routines): the test repo as the only repo, no connectors, no schedule, an API trigger. The prompt:

```text
Start the installed skill kitt-cloud:factory with the Skill tool.
If it is not available or does not start, stop at once: answer BLOCKED and the exact reason.
Then change no file, make no branch and no commit, do not replace the skill with steps of
your own, and do not look for it elsewhere or install it.

Only when the skill's report says OK: write the report, unchanged, to diagnosis.md in the
repo's root and commit it. Do not push and open no pull request.
```

It names no version and no marker, so a run that reports them has read them. The commit is the change that must be missing when the plugin is off.

The test repo has no kitt skill, no `extraKnownMarketplaces`, no Actions and no deployments, and the task's environment has no setup script that copies skills.

## Run it

1. **Run now** on the task's page.
2. The API trigger. The token is shown once; keep it out of chats and the repo:

   ```bash
   curl -X POST "https://api.anthropic.com/v1/claude_code/routines/$KITT_TASK/fire" \
     -H "Authorization: Bearer $KITT_TASK_TOKEN" \
     -H "anthropic-version: 2023-06-01" \
     -H "anthropic-beta: experimental-cc-routine-2026-04-01" \
     -H "Content-Type: application/json" -d '{}'
   ```

3. Turn `kitt-cloud` off in the account and fire again: the run answers `BLOCKED` and commits nothing. Turn it on again.

## When it fails

| In the session's log | What failed |
| -- | -- |
| the skill is not listed, the Skill tool does not know it | the installation: is the plugin on in the account the task runs as? |
| the skill is listed, the call fails or `BLOCKED` names a path or a file | the skill or the package |
| the report says `OK`, an error names a hook | a hook of another plugin; `kitt-cloud` has none |

A cloud environment can have hooks of its own: in the first run a stop hook asked for the unpushed commit to be pushed, and the run declined, because the prompt says not to.

The account's full `kitt`, from the marketplace, reaches the session as well when it is on: the first run listed its skills, its agent and the tools its hooks module registers. The report does not count that as another copy.

A skill copied into the repo or into `~/.claude/skills` proves only that a copy works. The report names one under `other copies` and is then `BLOCKED`.
