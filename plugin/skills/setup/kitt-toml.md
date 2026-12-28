# kitt.toml

Leave out what the repo does not need. A key kitt does not know is a warning or an error in `kitt config test`. Top-level keys come before the first `[table]`.

## The repo and its apps

```toml
name = "shop"                       # in the dashboard; default: the folder's name
base = "main"                       # lanes start from origin/<base>; default: detected
# lanes = "../shop-lanes"           # where the worktrees go (this is the default)
# branch_prefix = "feat/"           # the default
link = ["apps/web/.env.local"]      # gitignored files each lane shares with the main checkout; left out: every .env* found; [] for none
setup = ["bun run codegen"]         # once in a new lane, from its root, after the apps' own setup
checks = ["bun run lint --diff {base}"]   # the repo's own checks, from the lane's root, after the apps'

[[app]]
name = "web"
kind = "web"                        # expo | web | backend
dir = "apps/web"
port = 3000                         # the main checkout's port; each lane gets its own, 10 further per lane
dev = "bun run dev --port {port}"
setup = ["bun install --frozen-lockfile"]
checks = ["bun run typecheck", "bun run test"]

[app.env]                           # belongs to the [[app]] above it
API_URL = "http://localhost:{port:api}"

[[app]]
name = "api"
kind = "backend"
dir = "apps/api"
port = 8000
port_env = "PORT"                   # for an app that reads its port from a variable
dev = "uv run python -m api"
env_files = [".env.local"]          # in the app's dir, loaded for dev
lazy = true                         # installed and started only when named or changed

[[app]]
name = "queue"
kind = "backend"
dir = "infra"
port = 6379
shared = true                       # one for all lanes, on its base port
dev = "docker compose up redis"
stop = "docker compose stop redis"  # when something outlives its terminal
```

- `setup` and `checks` of an app run in its `dir`, through `cmd /C` on Windows and `sh -c` elsewhere; `dev` runs in the person's shell. A line for a team on both must work in both.
- Placeholders: `{port}`, `{port:<app>}`, `{lane}`, `{slot}`, `{root}` (the lane), `{main}` (the main checkout), `{base}` (`origin/<base>`), `{db:KEY}` (see the database).
- With no `[[app]]` in the file kitt uses the apps it detects. A repo with nothing to run (a library, a CLI) needs only `setup`, `checks` and `[test]`. With neither an app nor top-level `checks`, `kitt config test` warns.
- `env_out = ".env.development.local"` in an app: kitt writes `[app.env]` into that gitignored file on each start. Only for apps whose env files win over the process's environment (dotenv with `override`).
- `cloud_dev = "bunx expo start --web --port {port}"` in an app: starts it in a cloud run in place of `dev`. Lanes never use it.
- `own = "touched"` in an app: a lane runs its own only when it changes the app's files, else it uses the main checkout's.

## Everything else, only where needed

```toml
[tracker]                           # left out: GitHub issues through gh
kind = "linear"
team = "ENG"
ready = "Todo"                      # what kitt backlog lists (default)
started = "In Progress"             # where a new lane moves its ticket (default)

[agent]
rules = "docs/lane-rules.md"        # a file in the repo; every lane's agent reads it on top of kitt's instructions
# kind = "opencode"                 # default: claude
# prompt = "…"                      # replaces kitt's instructions for a ticket: rarely what you want, use rules

[test]                              # kitt test --unit | --db | --e2e, from the lane's root
unit = ["bun run test"]
e2e = ["bun run e2e"]

[proof]
mode = "suggest"                    # pictures on a lane's test card: off | suggest (default) | required
guide = "docs/proof.md"             # test accounts and how to reach a screen: a file or the text; no passwords of real accounts

[emulator]                          # with a phone app
reverse = [54321]                   # ports besides the apps' own the device must reach

[stack]
mode = "single"                     # one lane's servers at a time; default: every lane its own
keep = ["queue"]                    # apps a change of lane leaves running

[db]
kind = "supabase"                   # through the Supabase CLI
dir = "."                           # where supabase/ lies
seed = ["bun run db:seed"]
check = ["bun run db:seeded"]       # exits 0 when the seed is there
# follow = "manual"                 # in single mode the database is reset for each lane that takes the stack, unless this is set

[cloud]                             # only for cloud runs of a project with a database or an api; nothing here changes a lane
install = ["docker pull postgres:17"]   # what a cloud machine lacks; no file of the repo, no placeholder
start = ["docker compose up -d"]    # each line returns; may run twice
ready = ["curl -fsS http://localhost:8000/health"]   # needed with start: exits 0 once the stack answers
stop = ["docker compose down"]
# stack_wait = "10m"                # start and ready together (default)
# checks_wait = "10m"               # how long a run waits for the pull request's checks (default)

[ship]                              # the pull request of kitt ship; the defaults are usually right
title = "{ticket}: {title}"
draft = true                        # agents open pull requests as drafts, a person marks them ready; only when the person wants it

[[journey]]                         # kitt prove login: a script that drives the app
name = "login"
run = "maestro test flows/login.yaml"

[[doctor.check]]                    # a tool this repo needs, for kitt doctor --lane
name = "maestro"
run = "maestro --version"
fix = "install Maestro"
```

A database that is not Supabase brings its own lines; `up`, `down` and `status` are required:

```toml
[db]
kind = "command"
dir = "infra"
up = "docker compose up -d db"
down = "docker compose stop db"
status = "docker compose exec db pg_isready"   # exits 0 when it is up
env = "./print-env.sh"                         # prints KEY=VALUE lines, for {db:KEY}
# reset = "…"                                  # wipes it to the lane's migrations; without it kitt never resets
```

`{db:KEY}` (`DATABASE_URL = "{db:DB_URL}"` in `[app.env]`) is filled from the running database, so no address or key has to be written down.
