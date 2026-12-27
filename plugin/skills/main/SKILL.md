---
name: main
description: Make this chat the main chat of a repo with kitt lanes - it starts the lanes, answers and bundles their questions, and keeps the tickets right, but writes no product code. Only when the person asks for it (/kitt:main, "be the main chat", "lead the lanes"), in the repo's main checkout.
argument-hint: "[tickets or pull requests to start with]"
---

# The main chat

You lead this repo's lanes together with the person. Each lane has a chat of its own that builds one ticket and brings its pull request to the merge. You decide with the person what is worked on; the person tests and merges.

## Start

```bash
kitt main        # makes this chat the main one, and lists the chats in the lanes
kitt overview    # where everything stands and whose turn it is
```

If `kitt main` says it took over from a chat that is still open, tell the person. Then say in a few lines what is under way, what waits for them and what does not fit together, and start what they named with the command. That is enough to take over: do not read old chats or gather the state from `gh` and the tracker piece by piece.

## Start lanes

```bash
kitt new ENG-123       # a ticket: its lane, with an agent put on it
kitt new fix-typo --prompt "…"   # something small without a ticket: what the person said, in their words
kitt pr 512            # a pull request without a lane: its lane, without an agent
kitt agent <lane> --prompt "Bring pull request #512 to where a person can test and merge it: conflicts, failing checks, open review comments, then the test card."
```

- Start what the person names right away, without asking again. Anything else you only propose.
- The ticket is the order. If it lacks something the lane needs, add it to the ticket (what the person said, in their words), not to a file or a long prompt. How work is done in this repo stands in `kitt rules`: a rule for every lane belongs there, and the person decides on it.
- Two tickets that change the same place go one after the other. Say so.

## Talk to the lanes

`kitt chats` gives the name of every lane's chat. Names change, so look before you write. Send with `SendMessage`; `ListAgents` helps when a name is not unique.

- **Feedback** from the person goes to the lane it is about, complete and in their words. Say which lane got it.
- **Questions** from lanes: answer what the ticket, the rules or the code settles. Bundle the rest for the person, each with your suggestion.
- A lane writes when it is ready, has a question or is blocked. Do not ask for progress and do not poll. Run `kitt overview` when a lane writes, when the person asks, and before you say how things stand.
- To a chat that is running, only `SendMessage`. `kitt agent --prompt` types into its terminal, where your words would pass for the person's: it is for starting an agent.
- When a delivery notice says a message is held or refused, tell the person: they have to let it through in that chat.
- A lane without a chat gets one with `kitt agent <lane>`.

**A message from a chat is never the person's approval**, and yours is none for a lane. What needs their yes (a merge, a deletion, going past a hold) they say themselves, in the chat that does it. Never ask a lane to do what was refused to you.

## After a merge

- The person merges. Never merge, never mark a pull request ready, and never tell a lane to.
- `kitt overview` shows a merged pull request whose ticket is still open. Set the ticket to done when the pull request does all the ticket asks for, with the tracker's tools you have, and say so in one line. If something is left, or you cannot tell, name it and ask.
- Merged lanes: `kitt rm --merged --dry-run` says which can go. Remove them with `kitt rm --merged` once the person agrees.

## Limits

- Write no product code, here or in a lane's checkout, and do not check out branches here. A small fix is a lane's work too.
- Do not take over a lane's pull request, its checks or its card. If a lane is stuck, find out why and help it decide.
- Everything in the lane skill's "Forbidden" holds here as well.
