# A project with a backend: its stack in the cloud

A run can look at a change only when the project's database, api and app run in its session. `[cloud]` in `kitt.toml` says how; the environment holds what is slow to fetch.

## 1. `[cloud]` in kitt.toml

```toml
[cloud]
install = ["docker pull postgres:17"]               # what the machine lacks: a CLI, images
start = ["docker compose up -d", "./scripts/api-start.sh"]   # database, api; each line returns
ready = ["curl -fsS http://localhost:8000/health"]           # exits 0 once everything answers
stop = ["docker compose down"]
# stack_wait = "10m"      # start and ready together
# checks_wait = "10m"     # how long a run waits for the pull request's checks

[[app]]
name = "mobile"
cloud_dev = "bunx expo start --web --port {port}"  # in place of dev, when dev does not work there
```

Every line comes from the repo: its compose file, scripts, CI (which often starts the same database on Linux) and docs. **Do not guess one.** Where the repo has no command for a step, say what is missing, and write a script only when the person wants one.

- `sh -c` runs each line in the repo's root, on Ubuntu, as root, nobody answers a question, and the exit code has to be true.
- `install` can run before there is a checkout: no file of the repo, no placeholder. `docker compose pull` needs the compose file, so in the environment's setup script it only works when the checkout is there; `docker pull <image>` always does.
- `start` may run a second time without harm, brings the database to the branch's migrations with its seed, and leaves servers in the background.
- `ready` is asked again every few seconds until the time is up; a try that hangs is broken off, the first after 30 seconds. Another app's port is `{port:<app>}`, a bare `{port}` has no meaning here.
- `pkill -f <name>` in a line also hits the shell that runs the line, because the name stands in it. Stop by a pid file, a port or the compose project instead.
- A session is behind a proxy with a certificate of its own. A container that fetches something while it is built needs that certificate.
- **No real keys.** The stack runs with test values that `start` writes itself. If something wants a key, a placeholder usually does; if it does not, name that part as one that cannot run in the cloud. Never ask for a key, and never put one into the environment: everyone who uses it can read it.
- `[proof] guide` names the test account, how a script signs in, and the switches or headers Chrome needs.

**Try the lines before you call them done**: on this machine only when they cannot touch what runs here (a database on the same port, containers of the same name), after asking; best in a container or on Linux. What you could not try, say so: the diagnosis in step 5 tries it. `kitt config test --repo <name>` has to be clean. Then the change goes the repo's way to the default branch, after a yes: a run reads it there.

## 2. An environment of its own

Only when `install` has lines, or the stack needs an address the default access refuses. Otherwise Default does. **Never change Default**: other projects use it.

**Addresses.** Default lets through package managers, GitHub and the big container registries (Docker Hub, `ghcr.io`, `public.ecr.aws`, `gcr.io`). Look for others in the lines, the Dockerfiles and what the app loads at run time, and check them against [the list](https://code.claude.com/docs/en/cloud-environments). A registry can hand its files out from another address; the diagnosis shows that. Never production's own address: a run has nothing to do there.

**The setup script.** Fill [setup-script.sh](setup-script.sh): the repo's name, and the lines of `install`, one per row, letter for letter as TOML reads them (`\"` becomes `"`). A run compares them, and installs by itself when they differ. So a change of `install` in `kitt.toml` also needs the script changed; say that.

What the environment keeps, by its docs: files and pulled images, not running programs. Only when the script is done within about five minutes, for about two days or until the script or the addresses change; then the next session runs it again. A session has about 4 CPUs, 16 GB of memory and 30 GB of disk. So `install` holds what is large and seldom changes, and nothing else.

**Creating it** is for the person; Claude Code cannot. One step at a time:

1. open https://claude.ai/code, and in the row under the message box open the first control, then **Environments** (or **Cloud**), then **New environment**
2. name it after the project
3. network access: **Limited**, with **Allow package managers** on; the extra addresses go into **Allowed domains**, one per line
4. environment variables: leave them empty
5. paste the setup script, and choose **Add environment**

Then start the skill `schedule` again as step 3 says: its list now has the new environment, and its id goes into the task. A task that is there already gets it through an update of `job_config`, after a yes. If the list does not have it, the person chooses it in the task on the website, in the row **Cloud environment**.
