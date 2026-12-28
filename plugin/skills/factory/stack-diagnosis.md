# The stack's diagnosis

A run without a ticket number, in a repo with `[cloud]`: does the project run in this session, and can its app be seen signed in? The person reads the answer before the first ticket. Push nothing, commit nothing, write on no ticket, open no pull request, and repair nothing: what is wrong is named, with the place where it is put right.

1. Run the repo's own `setup` and that of the apps the stack or the picture needs, as a run with a ticket does. One that fails goes under `to fix`. Then run `start` of `stack.py` as step 3 of the skill says, once, and read its whole output. Every line has its time.
2. With `STACK READY` and an app that has pages: start it as step 6 says unless the stack did, sign in with the account `[proof] guide` names, and take one picture of a page behind the sign-in. An app without a sign-in: a picture of its first page. A project with an api alone: no picture, and `ready` is the answer.
3. Open the picture with the Read tool and look: is it the signed-in app? If the session has a tool that hands the person a file, give them the picture with it.
4. Run `stop`, and stop the app. `git status --short` has to show what it showed in step 1 of the skill; name what a line left behind.

For whatever failed, find the reason in the output and name the place:

| What the output shows | Where it is put right |
|---|---|
| a 403 from a proxy, `CONNECT tunnel failed`, a name that does not resolve | the environment's network access: name every address, one per line, for **Allowed domains** |
| `install: not from the environment` | the environment's setup script: missing, has other lines than `[cloud] install`, or failed. The run then installs by itself, and every run pays that time |
| an `install`, `start` or `ready` line that fails | that line in `kitt.toml`, or the script it calls |
| `was not done in time` | the line hangs or needs longer: `stack_wait` in `[cloud]` |
| a certificate that is not trusted, inside a container | the project's image or start line: this session's proxy has a certificate of its own, a container does not know it |
| a missing key or env file | the start line writes the file, with test values. Never ask for a real key |
| the app shows a sign-in page or an error | `[proof] guide`: the account, the way in, the switches or headers it needs |

End with this block and nothing after it. `OK` needs all of it: the stack ready and, where there is an app with pages, a picture you looked at that shows it signed in. Do not copy keys from the output into it.

```
KITT STACK DIAGNOSIS
status:        OK | FAILED
plugin:        <name> <version>
repo commit:   <sha>
install:       from the environment | in this run, <seconds>: <why> | none
start:         <seconds> | failed: <line, and why>
ready:         <seconds> | failed: <line, and why> | not reached
app:           <name>, answered after <seconds> | failed: <why> | started by the stack | none
signed in:     as <test account> | no: <why> | not needed
picture:       <what it shows> | none: <why>
blocked:       <addresses the network refused> | none
to fix:        <each point: what, and where> | nothing
```
