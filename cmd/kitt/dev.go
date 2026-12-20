package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// devTab is the one herdr tab of a lane's workspace (or space) its dev servers run in,
// side by side: what is running for this ticket is one glance.
const devTab = "dev"

// appEnv is the environment an app's dev server starts with in a lane: its env
// files, then the config's own values, then its port.
func appEnv(cfg RepoConfig, app App, lane Lane, dir string) map[string]string {
	env := map[string]string{}
	for _, name := range app.EnvFiles {
		readEnvFile(filepath.Join(dir, filepath.FromSlash(name)), env)
	}
	for key, value := range laneEnv(cfg, app, lane) {
		env[key] = value
	}
	return env
}

// readEnvFile adds a file's KEY=value lines to env, over what is there. A file
// that is not there adds nothing.
func readEnvFile(path string, env map[string]string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		env[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
}

// laneEnv is what the config itself sets for an app in a lane: its [app.env],
// expanded, and its port. It is all env_out writes; env files stay unwritten,
// their values are secrets as often as not.
func laneEnv(cfg RepoConfig, app App, lane Lane) map[string]string {
	env := map[string]string{}
	for key, value := range app.Env {
		env[key] = cfg.expand(value, app, lane)
	}
	if app.PortEnv != "" {
		env[app.PortEnv] = strconv.Itoa(app.port(lane.Slot))
	}
	return env
}

func envOutPath(app App, dir string) string {
	return filepath.Join(dir, filepath.FromSlash(app.EnvOut))
}

// writeEnvOut writes KEY=value lines, sorted, readable by the owner only, in
// one step. It never writes through a symlink: a linked env file is the main
// checkout's, and a lane's ports in it would reach every lane.
func writeEnvOut(path string, env map[string]string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fail("env_out %s is a symlink; choose a lane-local file", path)
	}
	var b strings.Builder
	b.WriteString("# Written by kitt up for this lane; kitt rewrites it on every start.\n")
	for _, key := range sortedKeys(env) {
		value, err := envValue(env[key])
		if err != nil {
			return fail("env_out %s: %s %s", path, key, err)
		}
		fmt.Fprintf(&b, "%s=%s\n", key, value)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// envValue writes a value so the dotenv parsers bundlers use (dotenv with
// dotenv-expand; Node's util.parseEnv with @expo/env's copy of dotenv-expand)
// read it back unchanged. Inside double quotes both turn \n into a line break
// (dotenv also \r); single quotes and backticks take everything as it is, line
// breaks included. The expander then runs on the value however it was quoted:
// it reads $NAME and ${NAME}, keeps $ written \$ (dropping the backslash of the
// one that names a variable first), and drops the backslash of every \$ left.
// A value no quoting carries through, or a CR (dotenv makes it a line break,
// Node drops it), is an error.
func envValue(value string) (string, error) {
	if strings.Contains(value, "\r") {
		return "", fmt.Errorf("has a carriage return, which dotenv and Expo read back differently")
	}
	var b strings.Builder
	slashes, named := 0, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' {
			slashes++
			b.WriteByte(c)
			continue
		}
		if c == '$' {
			names := envName(value, i+1) || i+1 < len(value) && value[i+1] == '{' && envName(value, i+2)
			if slashes > 0 && names {
				if named {
					// After $NAME or ${NAME, what follows may be its default, which the
					// expander leaves as it is: the count below would be one too many.
					return "", fmt.Errorf("has a \\$ after a $, which dotenv-expand reads back differently")
				}
				b.WriteByte('\\') // the expander takes one for $NAME, then one for every \$
			}
			b.WriteString(`\$`)
			named = named || names
		} else {
			b.WriteByte(c)
		}
		slashes = 0
	}
	escaped := b.String()
	switch {
	case !strings.ContainsAny(escaped, " \t#\"'`\n"):
		return escaped, nil
	case !strings.ContainsAny(value, `"\`):
		return `"` + escaped + `"`, nil
	case !strings.Contains(value, "'"):
		return "'" + escaped + "'", nil
	case !strings.Contains(value, "`"):
		return "`" + escaped + "`", nil
	case !strings.Contains(value, `"`) && !strings.Contains(escaped, `\n`) && !strings.Contains(escaped, `\r`):
		return `"` + escaped + `"`, nil
	}
	return "", fmt.Errorf("has ' and ` with \" or \\n, which no dotenv quoting reads back as it is")
}

// envName says whether a variable name starts at value[i], as dotenv-expand
// reads one after a $ ([\w.]).
func envName(value string, i int) bool {
	if i >= len(value) {
		return false
	}
	c := value[i]
	return c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// expoDotenv are the files Expo reads into a development Metro's environment,
// the first winning: .env.development.local, .env.local, .env.development, .env.
var expoDotenv = []string{".env.development.local", ".env.local", ".env.development", ".env"}

// envOutOutranked are the files the repo links into an expo app's directory
// that Expo reads before its env_out file: their values (the main checkout's)
// win over the lane's. A file Expo does not read at all ranks below every
// one. Other kinds are left out: a "web" app may be Vite or Next, whose orders
// differ (Vite puts .env.development over .env.local).
func envOutOutranked(cfg RepoConfig, app App) []string {
	if app.Kind != "expo" || app.EnvOut == "" {
		return nil
	}
	rank := func(name string) int {
		for i, known := range expoDotenv {
			if name == known {
				return i
			}
		}
		return len(expoDotenv)
	}
	dir := path.Clean(filepath.ToSlash(app.Dir))
	own := rank(path.Clean(filepath.ToSlash(app.EnvOut)))
	var above []string
	for _, link := range cfg.Link {
		link = path.Clean(filepath.ToSlash(link))
		if path.Dir(link) == dir && rank(path.Base(link)) < own {
			above = append(above, path.Base(link))
		}
	}
	return above
}

// envOutWarning is what `up` and `kitt doctor` say of an env_out file that a
// linked one outranks, or "".
func envOutWarning(cfg RepoConfig, app App) string {
	above := envOutOutranked(cfg, app)
	if len(above) == 0 {
		return ""
	}
	return fmt.Sprintf("warning: Expo reads linked %s before env_out %s, so the main checkout's values win: name env_out %s", strings.Join(above, ", "), app.EnvOut, expoDotenv[0])
}

// envOutIgnored says whether git ignores the env_out file. One it does not is
// committed by the next `git add -A`, ports of one lane and all.
func envOutIgnored(path string) bool {
	_, err := run(filepath.Dir(path), "git", "check-ignore", "-q", filepath.Base(path))
	return err == nil
}

// devHash names what an app's dev server is started with: the command, the
// directory, the environment and the env_out file.
func devHash(command, dir string, app App, env map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", command, dir, app.EnvOut)
	for _, key := range sortedKeys(env) {
		fmt.Fprintf(h, "%s=%s\x00", key, env[key])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func appDir(app App, lane Lane) string {
	root := lane.Path
	if app.Shared {
		root = lane.Main
	}
	return filepath.Join(root, filepath.FromSlash(app.Dir))
}

// cmdUp starts a lane's dev servers in the lane's dev tab, one pane each. An
// app that already answers on its port is left alone.
func cmdUp(args []string) error {
	rest, opts := flags(args, "print", "hosted")
	laneArg, only := "", []string{}
	if len(rest) > 0 {
		laneArg, only = rest[0], rest[1:]
	}
	lane, err := findLane(laneArg)
	if err != nil {
		// `kitt up mobile` inside a lane: the first word was an app, not a lane.
		if lane, err = findLane(""); err != nil {
			return err
		}
		only = rest
	}
	started, err := up(lane, only, opts["print"] != "", opts["hosted"] != "")
	for _, line := range started {
		fmt.Println(line)
	}
	return err
}

func up(lane Lane, only []string, printOnly, hosted bool) ([]string, error) {
	lines, _, err := upApps(lane, only, printOnly, false, hosted)
	return lines, err
}

// upApps is `up` with what some callers need beyond it: force takes the stack
// past another lane's hard lease (single mode), hosted lets apps start against a
// database that is not local, and restarted names the apps that were running
// and started again because their config changed. Every start goes through here.
func upApps(lane Lane, only []string, printOnly, force, hosted bool) (lines, restarted []string, err error) {
	if !lane.Managed {
		return nil, nil, fail("%s is not a lane yet: kitt adopt %s", lane.Name, lane.Name)
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	// {db:KEY} needs the database up, and a hosted one needs --hosted: say so before the stack is taken from anyone.
	running := wantedApps(lane, cfg, only)
	if cfg, err = cfg.withDB(lane, runTexts(running...)); err != nil {
		return nil, nil, err
	}
	uses, err := guardHosted(lane, cfg, running, hosted)
	if err != nil {
		return nil, nil, err
	}

	if cfg.Stack.single() && !printOnly {
		// One lane's stack at a time: this lane takes it, the one before stops.
		if err := needsHerdr(cfg); err != nil {
			return nil, nil, err
		}
		_, notes, err := acquireStack(lane, cfg, "soft", "up", 0, force)
		if err != nil {
			return nil, nil, err
		}
		lines = append(lines, notes...)
	}
	if !printOnly {
		var names []string
		for _, app := range running {
			names = append(names, app.Name)
		}
		setHosted(lane, names, uses)
	}
	workspace := ""
	var started map[string]DevStart
	if entry := loadState().Lanes[lane.key()]; entry != nil {
		started = entry.Dev
	}
	for _, app := range running {
		port := app.port(lane.Slot)
		dir := appDir(app, lane)
		command := cfg.expand(app.Dev, app, lane)
		env := appEnv(cfg, app, lane, dir)
		withHostedEnv(cfg, app, lane, env, uses)
		hash := devHash(command, dir, app, env)

		if listening(port) {
			// Up already: left alone, unless kitt started it with a config that has changed since.
			last, known := started[app.Name]
			if !known || last.Hash == hash || printOnly || !hasHerdr() {
				lines = append(lines, fmt.Sprintf("%-8s already up on %d", app.Name, port))
				continue
			}
			if last.Pane != "" {
				_ = herdrNow().closePane(last.Pane)
			}
			lines = append(lines, stopApps(lane, cfg, []App{app}, false)...)
			lines = append(lines, freePort(app.Name, port)...)
			lines = append(lines, fmt.Sprintf("%-8s its config changed: restarting", app.Name))
			restarted = append(restarted, app.Name)
		}

		if printOnly || !hasHerdr() {
			line := fmt.Sprintf("%-8s cd %s && %s%s", app.Name, dir, envPrefix(env), cfg.shown(app.Dev, app, lane))
			if app.EnvOut != "" {
				line += fmt.Sprintf("  (and writes %s)", envOutPath(app, dir))
			}
			lines = append(lines, line)
			continue
		}
		if !ensureSetup(lane, cfg, app) {
			lines = append(lines, fmt.Sprintf("%-8s not started: its install failed (kitt setup %s)", app.Name, lane.Name))
			continue
		}
		if app.EnvOut != "" {
			path := envOutPath(app, dir)
			if err := writeEnvOut(path, laneEnv(cfg, app, lane)); err != nil {
				lines = append(lines, fmt.Sprintf("%-8s not started: %s", app.Name, err))
				continue
			}
			if !envOutIgnored(path) {
				lines = append(lines, fmt.Sprintf("%-8s warning: env_out %s is not gitignored", app.Name, app.EnvOut))
			}
			if warning := envOutWarning(cfg, app); warning != "" {
				lines = append(lines, fmt.Sprintf("%-8s %s", app.Name, warning))
			}
		}
		if workspace == "" {
			if workspace, _ = herdrOpen(lane, false); workspace == "" {
				return lines, restarted, fail("could not open %s in %s", lane.Name, herdrName())
			}
		}

		if herdrNow().kind() == herdrApp {
			warnCmdSeparator(app.Dev)
		}
		pane, err := herdrNow().serve(workspace, dir, env, fmt.Sprintf("%s :%d", app.Name, port), command)
		if err != nil {
			return lines, restarted, err
		}
		recordDev(lane, app.Name, DevStart{Pane: pane, Hash: hash, At: time.Now()})
		lines = append(lines, fmt.Sprintf("%-8s starting on %d", app.Name, port))
	}
	// What the lane talks to but does not run its own of: the main checkout's, up as well.
	if !printOnly && hasHerdr() {
		lines = append(lines, mainsFor(lane, cfg, running, hosted)...)
	}
	if len(lines) == 0 {
		lines = append(lines, "nothing to start: no app of this repo has a `dev` command")
	}
	return lines, restarted, nil
}

// recordDev keeps how an app was started in the lane's state.
func recordDev(lane Lane, app string, start DevStart) {
	_ = updateState(func(s *State) {
		entry := s.laneEntry(lane)
		if entry.Dev == nil {
			entry.Dev = map[string]DevStart{}
		}
		entry.Dev[app] = start
	})
}

// cmdOpen opens a lane's web app in the browser, its ticket, or a pull request.
func cmdOpen(args []string) error {
	rest, opts := flags(args, "ticket", "github")
	say := func(said string, err error) error {
		if err != nil {
			return err
		}
		fmt.Println(said)
		return nil
	}
	if opts["ticket"] != "" {
		lane, err := findLane(strings.Join(rest, ""))
		if err != nil {
			return err
		}
		return say(openTicket(lane))
	}
	// A page by its address, or a GitHub issue by its number.
	if url := opts["url"]; url != "" {
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
			return fail("kitt open --url takes a web address, not %q", url)
		}
		return say("opened "+url, openLink(url))
	}
	if number := opts["issue"]; number != "" {
		repo, err := findRepo(opts["repo"])
		if err != nil {
			return err
		}
		if _, err := run(repo.Path, "gh", "issue", "view", number, "--web"); err != nil {
			return err
		}
		fmt.Println("opened issue #" + number)
		return nil
	}
	// A pull request opens where the repo's tracker is: the UIs never call gh themselves.
	if number := opts["pr"]; number != "" {
		// A repo kitt does not know (one of your pull requests elsewhere): by its GitHub name.
		if slug := opts["gh"]; slug != "" {
			if _, err := runTimeout("", 30*time.Second, "gh", "pr", "view", number, "--repo", slug, "--web"); err != nil {
				return err
			}
			fmt.Println("opened " + slug + "#" + number)
			return nil
		}
		repo, err := findRepo(opts["repo"])
		if err != nil {
			return err
		}
		return say(openPullRequest(repo, number, opts["github"] != ""))
	}
	laneArg := ""
	if len(rest) > 0 {
		laneArg = rest[0]
	}
	lane, err := findLane(laneArg)
	if err != nil {
		return err
	}
	message, err := openWeb(lane, rest[min(1, len(rest)):])
	if err != nil {
		return err
	}
	fmt.Println(message)
	return nil
}

func openWeb(lane Lane, only []string) (string, error) {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	var down []string
	for _, app := range cfg.Apps {
		if app.Kind != "web" || (len(only) > 0 && only[0] != app.Name) {
			continue
		}
		port := app.port(lane.Slot)
		if !listening(port) {
			down = append(down, fmt.Sprintf("%s (%d)", app.Name, port))
			continue
		}
		url := fmt.Sprintf("http://localhost:%d", port)
		return "browser → " + lane.Name + " " + app.Name + " " + url, openFile(url)
	}
	if len(down) > 0 {
		return "", fail("no web app of %s is running: %s. Start one with kitt up %s <app>", lane.Name, strings.Join(down, ", "), lane.Name)
	}
	return "", fail("%s has no web app", lane.Repo)
}

// cmdDown stops a lane's dev servers: each app's own stop line, then the dev tab.
func cmdDown(args []string) error {
	rest, _ := flags(args)
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	for _, line := range down(lane) {
		fmt.Println(line)
	}
	dropLease(lane)
	return nil
}

func down(lane Lane) []string {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	var apps []App
	for _, app := range cfg.Apps {
		if !app.Shared {
			apps = append(apps, app)
		}
	}
	lines := stopApps(lane, cfg, apps, true)
	var stopped []string
	for _, app := range apps {
		stopped = append(stopped, app.Name)
	}
	setHosted(lane, stopped, nil)
	// The phone Metro ran in a dev tab too (devPane): it went with them.
	forgetPhone(lane)
	return lines
}

// stopApps runs the stop line of each app and, with closeTabs, closes the
// lane's dev tabs, which ends every server running in them.
func stopApps(lane Lane, cfg RepoConfig, apps []App, closeTabs bool) []string {
	var lines []string

	closed := 0
	if workspace := herdrWorkspaceOf(lane.Main)[lane.key()]; closeTabs && workspace != "" {
		closed = herdrNow().stopDev(workspace)
	}

	// Closing a pane ends what runs in it, but not what that started elsewhere
	// (a container): the app's stop line takes that down.
	for _, app := range apps {
		if app.Stop == "" {
			continue
		}
		filled, err := cfg.withDB(lane, []string{app.Stop})
		if err != nil {
			lines = append(lines, fmt.Sprintf("%-8s stop not run: %s", app.Name, err))
			continue
		}
		line := filled.shellLine(app.Stop, app, lane)
		cmd := shellCommand(appDir(app, lane), line)
		if out, err := cmd.CombinedOutput(); err != nil {
			lines = append(lines, fmt.Sprintf("%-8s stop failed: %s", app.Name, filled.scrub(firstLine(strings.TrimSpace(string(out))))))
		} else {
			lines = append(lines, fmt.Sprintf("%-8s stopped", app.Name))
		}
	}
	if closeTabs {
		lines = append(lines, fmt.Sprintf("closed %d dev tabs of %s", closed, lane.Name))
	}
	return lines
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func envPrefix(env map[string]string) string {
	var b strings.Builder
	for _, key := range sortedKeys(env) {
		// Values of env files are secrets as often as not: name them, do not print them.
		fmt.Fprintf(&b, "%s=… ", key)
	}
	return b.String()
}
