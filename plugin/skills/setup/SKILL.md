---
name: setup
description: Set a repo up for kitt together with the person - registers it, works out what the lanes need from its scripts, CI and docs, writes kitt.toml, checks the file and tries it in a lane. Also fills in what an existing kitt.toml is missing. Only when the person asks for it (/kitt:setup, "set this repo up for kitt", "write the kitt.toml").
argument-hint: "[what to set up, when not everything: tracker, tests, an app…]"
---

# Set a repo up for kitt

The result is a `kitt.toml` that works: every command in it comes from the repo and has been run, or the person knows it has not. The person decides what no file can say; you find out the rest.

Work in the repo's main checkout. In a lane, say so and stop: the person runs `/kitt:setup` in the main checkout.

## 1. Is kitt there, and does it know the repo?

```bash
kitt doctor        # what kitt needs on this machine
kitt repo list     # the repos it knows, and which kitt.toml each uses
kitt detect        # what kitt sees in this repo; writes nothing
```

- **No `kitt` command:** it is a Go program built from a checkout of https://github.com/cephalofoil/kitt; its README has the lines under "Install", for Windows too. Show the person what you would run and where it installs to, and do it once they agree.
- **`kitt doctor`** also lists what this repo may not need (adb without a phone app, one herdr when the other is there). Name only what is missing and needed. Without herdr, lanes and checks work, but kitt starts no agents or dev servers by itself.
- **Not registered:** `kitt repo add`. It touches no file of the repo.

**There is a `kitt.toml` already:** read it and change only what is missing, wrong or asked for, with single edits. Never run `kitt init` over it: that writes the file anew and drops its comments. If `kitt detect` names a source in kitt's own folder, that is the file to edit.

## 2. Read the repo

Start from `kitt detect` and read what it cannot see: the scripts in `package.json`, justfile, Makefile and the like, the compose files, **the CI workflows**, `AGENTS.md`, `CLAUDE.md`, README and docs. The keys, with examples, are in [kitt-toml.md](kitt-toml.md): read it before you write.

| What | Settle |
|---|---|
| Apps | what really runs; drop what detection took for an app by mistake, add what it missed |
| Dev command | takes the lane's port through `{port}` or `port_env`. If the port cannot be changed, `shared = true` |
| Ports | the base port each app has today, no two the same |
| How apps find each other | the variable that holds another app's address goes into `[app.env]` with `{port:<app>}` |
| Checks | what CI runs for that app, as CI writes it; CI's repo-wide steps go into the top-level `checks` |
| Install | the frozen-lockfile form where the tool has one; what CI does before the checks (code generation) too |
| Env files | gitignored files a fresh checkout lacks: `link`; the ones that mean "local": `env_files` |
| Database | `[db]`, and whether one database serves all lanes |
| Tests | `[test]` unit, db, e2e: only layers the repo has |
| Cloud | `[cloud]` and an app's `cloud_dev`, only when the person wants cloud runs (`/kitt:factory-setup`) and the project has a database or an api. An existing section: check it, do not drop it |

Do not invent a command: each one comes from a file you read. For env files, the names of the variables are enough: take them from an example file, or list only the names, and never print a value.

## 3. Ask what no file says

Ask once, all together, each with your suggestion, and leave out what the repo already answers:

- **Tickets:** GitHub issues or Linear? For Linear: the team's key (the `ENG` in `ENG-123`), and which states mean "ready to start" and "in progress".
- **Rules for the lanes:** is there something every lane's agent has to know about working here (a check that runs only in CI, what must never be touched)? If yes, it goes into a file of the repo that `[agent] rules` names, in the person's words. No rules, no file. Do not repeat what `AGENTS.md` or `CLAUDE.md` says: agents read those anyway.
- **One stack or many:** only when the ports are fixed or the services are heavy: `[stack] mode = "single"`.
- **Where the file lives:** in the repo, for everyone (the default), or in kitt's own folder when the repo should stay untouched: `<kitt home>/repos/<repo folder>.toml`; `kitt config get --repo <name>` has the home under `kitt.home`.

**The Linear key never goes through you.** Ask the person to run `kitt tracker login` in a terminal of their own, outside this chat (not with `!` here either), and to type the key there. It is made in Linear under Settings, Security & access. If they paste a key into the chat, do not use or repeat it: tell them to revoke it and make a new one. No key, password or token goes into `kitt.toml` or any other file of the repo.

## 4. Write kitt.toml

Write only what the repo needs: a default needs no line. A comment says why where a value would surprise (why an app is shared, why a check differs from CI). Show the person the file, with what you are unsure of.

kitt uses the main checkout's file as soon as it is saved, for every lane without one of its own, committed or not.

## 5. Check it

```bash
kitt config test --repo <name>     # does it load; keys kitt does not know, two apps on one port, a missing Linear key
kitt detect                        # what kitt now uses: "# source:" must name the new file
```

`source: detected` with the file there means it does not load. Fix every error, and every warning about a key.

With Linear, once the person has logged in: `kitt tracker` (where the key comes from) and `kitt backlog` (the ready tickets; an empty list can mean a wrong state name).

Then try it in a lane made for that:

```bash
kitt new setup-try --apps <all apps, comma-separated>   # links and installs; a plain name starts no agent
kitt check setup-try --all                              # every app's checks and the repo's own
kitt up setup-try                                       # the dev servers, on the lane's ports
kitt down setup-try
kitt rm setup-try
```

- **Ask before `kitt up`** when `mode = "single"` or `[db]` is set: it stops the lane that has the stack, and may reset the database to this lane's migrations and seed.
- After `kitt up`, see that each app answers on the port `kitt new` printed, not only that it was started. Without herdr, `kitt up setup-try --print` gives the commands: run them yourself in the background, and stop them again.
- A check that fails: does it fail in CI, or on the base branch without kitt? Then it is the repo's problem; say so and leave the line. Otherwise the line, the install or a missing link is wrong: fix it and run it again.
- Always take the lane away again. If `kitt rm` refuses, look at what it names (often a generated file git does not ignore) before you think of `--force`.
- What you cannot try here (a phone app without an emulator, a database that is not running), name instead of calling it done.

## 6. Hand over

Say in a few lines: what kitt runs in this repo, what you tried and what came out, what is still open (the Linear key, a check that fails). Then offer to commit `kitt.toml` and the rules file on a branch with a pull request, the way this repo does it. Commit only once the person agrees.

What comes next for them: `kitt new <ticket>` starts the first lane, `kitt dash` shows them all, `/kitt:main` makes a chat that leads them.
