---
name: proof-sheet
description: Draw the full proof sheet of a kitt lane on demand and give it to the person as an HTML artifact to look through - every state as a screenshot, what changed drawn onto it, a verdict per acceptance criterion. Only when the person asks for a proof or a proof sheet; a lane's normal end is the test card (kitt card).
argument-hint: "[what to show, or an issue]"
---

# The proof sheet, on demand

The person wants to look at a change in detail. Nobody else starts this: it takes the emulator and many minutes, and most changes are better served by the lane's test card.

What the person typed after the command says what to show. Without it, show what a person can see of the change, not every criterion.

## 1. Settle what to show

- Read the issue (`kitt issue`) and the diff. Pick the states a picture tells something about: a changed screen before and after, a new screen, an edge case that looks different.
- Leave out what no picture proves (stored data, a race, an API answer). Name the test that covers it in the sheet's `checks` as `not visible`.
- When nothing of the change can be seen, say so and stop, before anything is started.
- A sheet that is there already (`kitt proof status`, `kitt status --json`: `proof.sheet`) and still of this code needs no new run: go to step 3.
- Tell the person in one line what the sheet will show, then go on without waiting.

## 2. Have it made

Start the `kitt:prover` agent in the foreground (it needs Bash and Read), and give it:

- the lane's path, the issue's id and the base branch (`origin/<base branch>`, which its diff is against),
- the states from step 1, each with the criterion it belongs to, and the criteria you left out with the reason,
- the screens that changed, each with one sentence on what changed for the person,
- how to reach each state: the journey for `kitt prove`, or the steps through the app, with what they need first (signed in as whom, which data to create or seed, a deep link); prepare the data now, so it does not have to build it by hand,
- for a change to an existing screen or a bug, the base to prove against: `kitt fork` or a lane at the base, never a bare `git worktree`,
- the language the sheet's texts are in: the ticket's,
- for a new version after a fix, what changed since the last sheet.

It changes no code, commits nothing and posts nothing. When it reports a mismatch, add what is missing and start it again. When the stack is held by another lane, report that and stop. When a shot shows that the change is broken, tell the person: whether to fix it now is their decision.

## 3. Hand it over as a page

```bash
kitt proof sheet html          # one HTML file with its shots in it: prints the path
```

Read the shots the sheet shows before you hand it over. Then:

- **Publish the file as an artifact** with the artifact tool you have (from the file on disk, not by copying its text) and give the person the link. It is private to them. For a new version, publish to the same artifact.
- **Without an artifact tool**, or when kitt says the shots are from a hosted database: do not publish. Open it on this machine with `kitt proof open` and give the path.

Say in two or three sentences what the sheet shows and what is wrong or open. It does not go on the ticket: `kitt proof sheet post` only when the person asks for that. Never run `kitt proof sheet prune` on your own: it deletes proof folders.
