// kitt runs parallel work on a repo as lanes: one worktree per ticket, each with
// its own ports, its own agent in herdr, and a proof that the change works.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const usage = `kitt — lanes for parallel work

  kitt dash [--workspace]        the dashboard (--workspace opens it as a herdr workspace or app space)
  kitt new <issue|ticket|name>   a new lane: worktree, branch, linked env files, setup
        [--prompt t] [--no-agent]  an issue lane starts an agent on the issue; --prompt gives any lane one
        [--prompt-env VAR]         the prompt from an environment variable (Linear's LINEAR_PROMPT)
        [--blank] [--up] [--force] [--hosted]  a blank agent, whatever the lane is for · its dev servers started · past another lane's hold
        [--with claude|opencode]   the agent to start; the lane keeps it (default: [agent] kind)
        [--branch b] [--dir d]     the branch to use instead of branch_prefix + name · the repo by a directory
        [--apps web,admin]         the apps the lane is about, when not the repo's usual ones
        [--name lane]              the lane's name, where the one from the branch is taken
        [--repo r] [--base ref] [--focus] [--no-setup]
  kitt pr <number>               a pull request's lane: its branch checked out, installed; its lane when it has one
  kitt review [<number>]         kitt pr, then its servers up and the phone's code; no number lists the PRs' lanes
        [--rebase] [--check]       into it; installs only when a lockfile changed, Metro reloads from its cache, and the
        [--no-up] [--no-phone]     phone's address is the same for every PR · on the base first · the checks after
        [--host ip] [--repo r]     · without starting servers · without the phone's address; no number: what is on it
  kitt agent [lane] [--prompt t] [--with k]  start the lane's agent, or hand the running one a prompt
  kitt overview [repo] [--fresh] where everything stands and whose turn it is, a line each: the dashboard as text (--all: every repo)
  kitt chats [repo] [--json]     who to write to: the main chat and the chat in each lane, by the names they have now
  kitt main                      make the Claude Code chat this runs in the repo's main chat (/kitt:main does it)
  kitt ls [--all] [--json]       the lanes (--json adds each lane's Space and its Servers)
  kitt backlog [--repo r] [--json]  the repo's open issues (a Linear tracker: the team's issues in its ready state), and which has a lane
  kitt issue [issue|lane] [--repo r] [--json]  one issue from the repo's tracker, GitHub or Linear: title, state, URL, description
                                 and comments, newest last, kitt's own proof comments marked; no name is this lane's
  kitt ticket [<issue> [lane]]   the lane's ticket: its own, else the one of its pull request; with an issue the lane is for that one
        [--closes]                 from now on, and in a Linear repo its pull request is linked to it (--closes: merging it closes it)
        [--pr n [--repo r]]        the same link for a pull request without a lane
  kitt tracker [login] [--repo r]  the repo's tracker and where its token comes from; login keeps a Linear API key (read without echo, mode 0600)
  kitt cloud <ticket> [--again]  start the cloud run for a ticket (/kitt:factory-setup makes its task) and print the session's link;
        [--open] [--repo r]        --again when a lane, a pull request or a run has it, as after a comment on the ticket · the link
                                 opened in the browser · the repo, when the ticket's Linear team does not name it
  kitt cloud login [--repo r]    keep the task's Fire URL and token in kitt's folder; you type the token, it is never shown
  kitt cloud [--repo r]          the repo's task and where its token is kept
  kitt focus [lane]              go into a lane: its herdr workspace, its dev servers, its app in the emulator
        [--blank | --agent | --prompt t | --new-agent]  with a blank agent, one on its issue, one told t, or one more
        [--no-up | --restart] [--force] [--hosted]  without the servers · with them stopped and started again · past another lane's hold
        [--with claude|opencode]   the agent to start, kept for the lane
  kitt up [lane] [app...] [--hosted]  start the lane's dev servers on its own ports
  kitt down [lane]               stop them
  kitt emu [lane] [--force]      point the emulator at the lane's Metro
  kitt client [lane] [--json]    whether the dev client on the device holds the lane's native code (its fingerprint):
                                 current, stale, missing, or unknown when kitt did not build it
  kitt client build [lane] [--force]  build the lane's dev client in kitt's build checkout (a short path) and install it;
                                 a kept build of the same native code installs in seconds
  kitt phone [lane] [--host ip] [--hosted]  the lane's Metro for a phone on the Wi-Fi (a second one, told this machine's address,
                                 unless the app has phone = "shared"); prints the code to scan
  kitt phone use [lane]          send the lane to the phone: one address ([device] port, 8080) the dev client keeps, the app reloads
  kitt phone status | off        which lane is on the phone and whether it is connected · end the relay
  kitt claim [lane] [--hosted]   take the stack for a test (single mode) and start the lane's servers
        [--reset]                  and reset the database for the lane
        [--wait 10m] [--reason t]  wait for a lane holding it · say what for
  kitt release [lane] [--down]   hand the stack back; --down also stops the servers
  kitt who [--json]              which lane holds each repo's stack, and the emulator
  kitt open [lane] [app]         open the lane's web app in the browser
  kitt open --pr <n> [--repo r] [--github]  open a pull request where the repo's tracker is: GitHub, or Linear's review page
                                 (in Linear's desktop app when there is one); --github always opens it on GitHub
  kitt open --ticket [lane]      open the lane's issue on GitHub or its ticket in Linear
  kitt env [lane]                the lane's ports
  kitt rules [lane]              how this repo wants work done in a lane ([agent] rules in kitt.toml)
  kitt status [lane] [--json]    the lane's ports, who holds the stack, and the database its env files point at;
                                 --json: its tracker, ticket and proof (docs/contract.md)
  kitt check [lane] [--all]      run the repo's checks for the apps the lane touched, then the repo's own
        [--app a]                  one app's checks only; exits 1 when any check fails
        [--json]                   the result as JSON on stdout, the progress on stderr (docs/contract.md)
        [--strict]                 passes only when every check the base commit's kitt.toml asks for ran and passed on a clean
        [--base ref] [--run-id id] commit that did not change meanwhile · the commit that says what is required · the run's name
  kitt check --verify <file> [lane]  does the JSON of a --strict run still hold for the lane as it is now? exits 1 when not
        [--app a] [--base ref] [--run-id id] [--json]  and is it of this app, base and run
  kitt test [lane] [--unit | --db | --e2e | --changed]  the [test] lines of a layer (default --unit); --db first makes the database
                                 up and this lane's; --changed runs the checks of the apps the lane touched; exit 1 when a line fails
  kitt prove <journey> [lane] [--keep-db] [--hosted] [--no-post]  one proof end to end: proof begin, the [[journey]]'s command,
                                 its screenshots and a final screen added, proof end (pass when it exits 0), posted on the
                                 lane's ticket through the tracker
  kitt ship [lane] [--force] [--dry-run]  kitt check, then one push and one draft pull request (body from [ship]); refuses on a
                                 red check or a stale or failed proof unless --force, which the body names
  kitt ship --ready [lane]       mark the lane's pull request ready: a person's step, agents never pass it
  kitt db up | down | status | seed | reset | use [lane] [--hosted]  the database of [db] in kitt.toml: start it, stop it,
                                 say where it points, what is pending and whether the seed is there, run the seed lines,
                                 or wipe it to the lane's migrations and seed (reset and use both make the lane its owner)
  kitt fork <slice> [--lane l]   a sub-worktree of the lane for one slice: branch <lane-branch>-<slice> from its tip,
        [--apps a,b] [--no-setup]  installed (hooks included) so commits run the repo's hooks; kitt rm removes it
  kitt card init [lane]          start the lane's test card: what is new, how to try it, what was not checked
  kitt card post [file.md]       put it on the ticket (or the pull request without one): one comment, edited from then on
        [--lane l] [--dry-run] [--not-visible why]
  kitt card pair <before.png> <after.png> [--crop x,y,w,h] [--out f.png]  two shots side by side as one picture for it
  kitt card [lane]               where the lane's card is, and whether the code changed since
  kitt proof begin [--wait 10m] [--hosted] [--keep-db]  take the emulator (and the stack in single mode), load the lane's app
  kitt proof shot <label>        a screenshot into the proof
  kitt proof add <file> [label]  any other image into the proof
  kitt proof end --pass|--fail   release the emulator and the stack, write the proof page
  kitt proof open [lane] [--run]  look at a lane's proof: its ticket's newest proof sheet, else the last run's page (--run: always that)
  kitt proof sheet init [lane]   the issue's proof sheet from the lane's last proof: shots copied in, proof.json started
                                 (or moved to its next version); --issue names it when the lane has no ticket
  kitt proof sheet [spec|issue]  draw the sheet: panels (compare, feature, sequence), marks drawn onto the shots, the
        [--grid] [--out f.png]     acceptance criteria and the versions; --grid lays a pixel grid over every shot
  kitt proof sheet html [spec|issue]  the sheet as one HTML file with its shots in it, to look through or publish
  kitt proof sheet marks <before.png> <after.png>  boxes around what differs between two shots, as marks
  kitt proof sheet grid <shot>   one shot with its pixel grid, for placing marks by hand
  kitt proof sheet post [spec|issue]  the sheet on the issue: one comment, edited on every new version
  kitt proof sheet prune [--dry-run]  remove the proofs and sheets of done or canceled issues
  kitt adopt [lane|path]         make an existing worktree a lane
  kitt link [lane]               link the env files again
  kitt setup [lane]              install what the lane runs and is not installed yet
  kitt restore [repo] [--all]    open the repo in herdr again: its workspace, under it the lanes that were open · --all every lane
  kitt rm <lane> [--force]       remove a lane that holds nothing unsaved
  kitt rm --merged [--dry-run]   remove every lane whose PR is merged, tip on the remote and tree clean; says why it keeps the rest
        [--repo r]
  kitt repo add [path] | list [--json] | rm <name>
  kitt init [path]               set a repo up: what kitt detects, shown piece by piece to keep, edit or drop
        [--agent]                  an agent reads the repo first and fills in what detection cannot see
        [--home] [--yes]           write into kitt's folder, not the repo · take everything without asking
                                 (in Claude Code, /kitt:setup reads the repo, writes the file with you and tries it)
  kitt detect [path]             print what kitt detects in a repo; registers and writes nothing
  kitt herdr [use app|tui|auto]  which herdr kitt uses and why · set it for good
  kitt herdr install [--no-layout] [--no-sidebar]  put kitt into the herdr app: a kitt button beside the tab bar, ctrl-shift-j,
                                 one sidebar list (pinned agents, spaces with their agents); --no-sidebar keeps the app's lists
  kitt herdr uninstall           take it out again
  kitt opencode [install|uninstall]  pr-watch and the herdr app's status for opencode: in lanes by themselves, everywhere with install
  kitt doctor                    what kitt needs and whether it is there
  kitt doctor --lane [lane] [--json]  one lane's checks, read-only: setup, database (CLI, Docker, up, owner, migrations,
                                 seed, hosted), env_out files, device, and the repo's [[doctor.check]]; exit 1 on a failure
  kitt logo                      the dashboard's logo in its variants (KITT_LOGO picks one)
  kitt view                      what the dashboards show, as JSON (the view model, docs/contract.md)
  kitt serve [--detach|--status|--stop]  keep that view in view.json for the herdr app's mod, as it changes
  kitt act --action <id> [--row <row>]   run one action a dashboard shows (JSON in docs/contract.md)
  kitt config get|set|test [--repo r]    the settings: kitt's own and a repo's kitt.toml, as JSON

The emulator is an Android emulator through adb or, on a Mac, a booted iOS simulator;
kitt picks the one running (Android first). KITT_PLATFORM=android|ios, or platform in
kitt.toml's [emulator], chooses.

[stack] mode = "single" in kitt.toml runs one lane's servers at a time: focus and up take
the stack over and stop the lane that had it; a proof or a claim holds it until released.

[db] in kitt.toml names the database the apps use: kind "supabase" runs the Supabase CLI, kind "command" the
repo's own lines. {db:KEY} in an app's env or lines is filled from the database's own output, and fails
with "run kitt db up" while it is down. With follow = "stack" (the default in single mode) the database is reset to the
lane's migrations and seed whenever a lane takes the stack, after a one-time data dump; a proof begin resets it too (--keep-db). With [db], up, focus, claim, proof begin, phone and new --up refuse
an app whose database variable points past this machine (naming it) unless --hosted; db seed likewise.

[tracker] in kitt.toml picks where issues live: kind "github" (the default, through gh) or "linear" with team, ready ("Todo")
and started ("In Progress"). With Linear, new ENG-123 uses the issue's branch name, starts the agent on its title, URL and
description, and moves it to started; backlog lists the issues in ready. The key is LINEAR_API_KEY or kitt tracker login,
never kitt.toml.

A lane is named by its name, <repo>/<name>, its issue number or ticket, or nothing at all
inside its directory.

kitt works with the herdr TUI (a lane is a workspace) or the herdr app (a lane
is a space). --herdr=app|tui|auto before the command picks one, else KITT_HERDR,
else what kitt herdr use set, else auto: the herdr kitt runs inside, else the app
when it answers, else the TUI. Nothing asks on stdin but kitt init (--yes);
scripts pass focus --blank|--agent|--prompt t|--no-up and new --blank|--prompt t.
`

func main() {
	args, err := herdrArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "kitt:", err)
		os.Exit(2)
	}
	if len(args) == 0 {
		fmt.Print(usage)
		return
	}
	commands := map[string]func([]string) error{
		"dash": cmdDash, "new": cmdNew, "backlog": cmdBacklog, "issue": cmdIssue, "ls": cmdLs, "overview": cmdOverview, "chats": cmdChats, "main": cmdMain, "list": cmdLs, "focus": cmdFocus, "up": cmdUp, "down": cmdDown,
		"emu": cmdEmu, "client": cmdClient, "phone": cmdPhone, "env": cmdEnv, "check": cmdCheck, "proof": cmdProof, "card": cmdCard, "adopt": cmdAdopt, "link": cmdLink,
		"rm": cmdRm, "review": cmdReview, "agent": cmdAgent, "rules": cmdRules, "logo": cmdLogo, "setup": cmdSetup, "pr": cmdPr, "open": cmdOpen, "detect": cmdDetect, "repo": cmdRepo, "init": cmdInit, "doctor": cmdDoctor,
		"claim": cmdClaim, "release": cmdRelease, "who": cmdWho, "status": cmdStatus, "fork": cmdFork, "db": cmdDB,
		"tracker": cmdTracker, "cloud": cmdCloud, "ticket": cmdTicket, "test": cmdTest, "prove": cmdProve, "ship": cmdShip, "herdr": cmdHerdr, "run-env": cmdRunEnv, "opencode": cmdOpencode,
		"serve": cmdServe, "view": cmdView, "act": cmdAct, "config": cmdConfig, "restore": cmdRestore,
	}
	command, ok := commands[args[0]]
	if !ok {
		if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
			fmt.Print(usage)
			return
		}
		fmt.Fprintf(os.Stderr, "kitt: unknown command %q\n\n%s", args[0], usage)
		os.Exit(2)
	}
	if err := command(args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "kitt:", err)
		os.Exit(1)
	}
}

func cmdDoctor(args []string) error {
	if rest, opts := flags(args, "lane", "json"); opts["lane"] != "" {
		return cmdDoctorLane(rest, opts["json"] != "")
	}
	line := func(ok bool, name, detail string) {
		mark := "✓"
		if !ok {
			mark = "✗"
		}
		fmt.Printf("%s %-9s %s\n", mark, name, detail)
	}
	for _, tool := range []struct{ name, why string }{
		{"git", "worktrees"}, {"gh", "issues and pull requests"}, {"herdr", "the herdr TUI: workspaces and agents"},
		{"herdr-app", "the herdr app: spaces and agents"}, {"hc", "herdr-core, the herdr app's terminals"},
	} {
		// The herdr app's programs are found where it installs them, PATH or not.
		path, err := exec.LookPath(tool.name)
		if found := toolPath(tool.name); found != "" {
			path, err = found, nil
		}
		line(err == nil, tool.name, tool.why+"  "+path)
	}
	// opencode is a lane agent to choose, not a need: only said when it is there.
	if path, err := exec.LookPath(kindOpencode); err == nil {
		line(true, "opencode", "a lane agent (--with opencode); pr-watch comes with it  "+path)
		if hasTUIIntegration() == "missing" {
			line(false, "oc status", "the herdr TUI shows opencode's status after: herdr integration install opencode")
		}
	}
	// The phone app runs on an Android emulator through adb or, on a Mac, an iOS
	// simulator through simctl; one of them is enough.
	adb, adbErr := exec.LookPath("adb")
	if runtime.GOOS == "darwin" {
		xcrun, simErr := exec.LookPath("xcrun")
		line(adbErr == nil || simErr == nil, "adb", "Android emulator  "+orText(adb, "not installed (optional with the iOS simulator)"))
		line(simErr == nil, "simctl", "iOS simulator  "+orText(xcrun, "install Xcode"))
		if simErr == nil {
			// Not needed, but without one an agent reaches a screen only by deep link.
			driver := "neither axe nor idb: an agent can open screens by deep link only"
			for _, tool := range []string{"axe", "idb"} {
				if path, err := exec.LookPath(tool); err == nil {
					driver = tool + " drives the simulator (tap, type, describe-ui)  " + path
					break
				}
			}
			fmt.Printf("· %-9s %s\n", "ui", driver)
		}
	} else {
		line(adbErr == nil, "adb", "the emulator  "+adb)
	}
	// Inside a repo (or lane) its kitt.toml says which device it wants.
	cfg, from := RepoConfig{}, ""
	if lane, err := findLane(""); err == nil {
		cfg, from = loadRepoConfig(lane.Main, lane.Path), "  for "+lane.Repo
	}
	if dev, err := pickDevice(cfg); err == nil {
		line(true, "device", dev.String()+from+"  (KITT_PLATFORM=android|ios to choose)")
	} else {
		line(false, "device", err.Error()+from)
	}
	line(tuiAnswers(), "herdr up", "the herdr server answers")
	line(appAnswers(), "app up", "the herdr app answers")
	using := "none"
	if b := herdrNow(); b != nil {
		using = b.kind()
	}
	line(hasHerdr(), "uses", using+" ("+herdrWhyText+")")
	for _, app := range cfg.Apps {
		if warning := envOutWarning(cfg, app); warning != "" {
			line(false, "env_out", app.Name+": "+strings.TrimPrefix(warning, "warning: ")+from)
		}
	}

	dir, err := os.MkdirTemp("", "kitt-doctor")
	if err == nil {
		defer os.RemoveAll(dir)
		target := dir + string(os.PathSeparator) + "a"
		_ = os.WriteFile(target, []byte("x"), 0o600)
		err = os.Symlink(target, dir+string(os.PathSeparator)+"b")
	}
	line(err == nil, "symlinks", "env files are linked into lanes (Windows: Developer Mode)")

	repos := loadGlobal().Repos
	line(len(repos) > 0, "repos", fmt.Sprintf("%d registered  (%s)", len(repos), configDir()))
	return nil
}

func orText(value, otherwise string) string {
	if value == "" {
		return otherwise
	}
	return value
}
