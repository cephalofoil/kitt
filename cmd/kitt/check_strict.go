package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/x/ansi"
)

// `kitt check --strict` is the check something is released on. What has to run is
// what the base commit's kitt.toml says, not the lane's: a lane cannot drop a check
// it fails. Its report names the commit it is about, and `kitt check --verify` says
// whether it still holds. Neither reads the lane's last result from kitt's state.

const checkReportVersion = 1

const (
	checkPassed = "passed"
	checkFailed = "failed"
	checkNotRun = "not_run"
)

// CheckLine is one check line and what came of it.
type CheckLine struct {
	// App is the app's name, "repo" for the repo's own checks.
	App string `json:"app"`
	// Name is the line as kitt.toml has it, Command the one that ran, {port} and the rest filled.
	Name    string `json:"name"`
	Command string `json:"command"`
	Status  string `json:"status"`
	Ms      int64  `json:"ms"`
	// Error is the end of a failed line's output, without colours and secrets kitt knows of.
	Error string `json:"error,omitempty"`
}

// CheckSetup is an app's setup before its checks: ok, failed, or not_run where it
// is not kitt's to run (the main checkout, a shared app, an app without one).
type CheckSetup struct {
	App    string `json:"app"`
	Status string `json:"status"`
}

// CheckReport is `kitt check --json` (docs/contract.md).
type CheckReport struct {
	V      int    `json:"v"`
	OK     bool   `json:"ok"`
	Strict bool   `json:"strict"`
	RunID  string `json:"run_id"`
	Repo   string `json:"repo"`
	Lane   string `json:"lane"`
	// App is --app, All is --all: what the run was about.
	App string `json:"app,omitempty"`
	All bool   `json:"all"`
	// Base is the commit whose kitt.toml said what is required ("" without --strict).
	Base     string       `json:"base,omitempty"`
	Commit   string       `json:"commit"`
	Tree     string       `json:"tree"`
	Started  time.Time    `json:"started"`
	Finished time.Time    `json:"finished"`
	Checks   []CheckLine  `json:"checks"`
	Setup    []CheckSetup `json:"setup"`
	Problems []string     `json:"problems"`
}

var runIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

func newRunID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return time.Now().UTC().Format("20060102-150405-") + hex.EncodeToString(b[:])
}

// cmdCheckReport is `kitt check` with --strict, --json or --verify; without any of
// them it leaves the command to the plain run.
func cmdCheckReport(lane Lane, opts map[string]string) (bool, error) {
	given := func(name string) bool { _, ok := opts[name]; return ok }
	// `--app --strict` would take the option for the app's name and run the plain check, which passes.
	for _, name := range []string{"app", "base", "run-id", "verify"} {
		if strings.HasPrefix(opts[name], "--") || (given(name) && name != "app" && opts[name] == "") {
			return true, fail("--%s needs a value", name)
		}
	}
	verify, strict, asJSON := given("verify"), given("strict"), given("json")
	if !verify && !strict && (given("base") || given("run-id") && !asJSON) {
		return true, fail("--base and --run-id go with --strict or --verify")
	}
	if given("run-id") && !runIDPattern.MatchString(opts["run-id"]) {
		return true, fail("--run-id is 1 to 32 of a-z, 0-9 and -")
	}
	if verify {
		if strict {
			return true, fail("--verify runs no checks: leave --strict out")
		}
		return true, verifyCommand(lane, opts, asJSON)
	}
	if !strict && !asJSON {
		return false, nil
	}
	if strict && given("app") && opts["app"] == "" {
		return true, fail("--app needs a value")
	}

	runID := orText(opts["run-id"], newRunID())
	out := os.Stdout
	if asJSON {
		// Everything that prints on the way (a setup, each result) goes to stderr.
		os.Stdout = os.Stderr
		defer func() { os.Stdout = out }()
	}
	var r CheckReport
	if strict {
		r = strictCheck(lane, opts["base"], opts["app"], given("all"), runID)
	} else {
		r = plainReport(lane, opts["app"], given("all"), runID)
	}
	if asJSON {
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return true, err
		}
		fmt.Fprintln(out, string(data))
	} else {
		for _, problem := range r.Problems {
			fmt.Printf("✗ %s\n", problem)
		}
		fmt.Printf("run %s  commit %s  base %s\n", r.RunID, short(r.Commit), short(r.Base))
	}
	if r.OK {
		return true, nil
	}
	passed := 0
	for _, c := range r.Checks {
		if c.Status == checkPassed {
			passed++
		}
	}
	if strict {
		return true, fail("strict check not passed: %d of %d required checks passed", passed, len(r.Checks))
	}
	return true, fail("%d of %d checks failed", len(r.Checks)-passed, len(r.Checks))
}

// plainReport is the plain run as a report: the same lines, the same exit status.
func plainReport(lane Lane, only string, all bool, runID string) CheckReport {
	started := time.Now()
	cfg := loadRepoConfig(lane.Main, lane.Path)
	apps := touchedApps(lane, cfg)
	if all {
		apps = cfg.Apps
	}
	done := runChecks(lane, cfg, apps, only, true, false)
	r := CheckReport{V: checkReportVersion, OK: len(done.Result.Failed) == 0, RunID: runID, Repo: lane.Repo, Lane: lane.Name, App: only, All: all,
		Commit: done.Result.Commit, Tree: done.Result.Tree, Started: started, Finished: time.Now(),
		Checks: listOf(done.Checks), Setup: listOf(done.Setup), Problems: []string{}}
	if done.Problem != "" {
		r.Problems = append(r.Problems, done.Problem)
	}
	return r
}

// listOf keeps an empty list a list in JSON.
func listOf[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

func strictCheck(lane Lane, baseRef, only string, all bool, runID string) CheckReport {
	r := CheckReport{V: checkReportVersion, Strict: true, RunID: runID, Repo: lane.Repo, Lane: lane.Name, App: only, All: all,
		Started: time.Now(), Setup: []CheckSetup{}}
	before, problems := standOf(lane)
	r.Commit, r.Tree = before.Commit, before.Tree
	plan, planProblems := strictPlan(lane, baseRef, only, all)
	problems = append(problems, planProblems...)
	r.Base, r.Checks = plan.Base, listOf(plan.Lines)

	if len(problems) == 0 {
		done := runChecks(lane, plan.Cfg, plan.Apps, only, true, true)
		r.Checks, r.Setup = listOf(done.Checks), listOf(done.Setup)
		if done.Problem != "" {
			problems = append(problems, done.Problem)
		}
		for _, s := range r.Setup {
			if s.Status == checkFailed {
				problems = append(problems, fmt.Sprintf("the setup of %s failed", s.App))
			}
		}
		problems = append(problems, linesProblems(plan.Lines, r.Checks)...)
		after, afterProblems := standOf(lane)
		if after.Commit != before.Commit || after.Tree != before.Tree {
			problems = append(problems, fmt.Sprintf("the commit changed during the run: %s, now %s", short(before.Commit), short(after.Commit)))
		}
		for _, p := range afterProblems {
			problems = append(problems, "after the run: "+p)
		}
	}
	r.Finished, r.Problems = time.Now(), listOf(problems)
	r.OK = len(problems) == 0
	return r
}

// linesProblems says what keeps these results from being every required line, passed.
func linesProblems(required, got []CheckLine) []string {
	if len(required) == 0 {
		return []string{"no required checks"}
	}
	var problems []string
	for i, want := range required {
		switch {
		case i >= len(got) || got[i].App != want.App || got[i].Name != want.Name:
			return append(problems, fmt.Sprintf("no result for the required check %s: %s", want.App, want.Name))
		case got[i].Status == checkNotRun:
			problems = append(problems, fmt.Sprintf("did not run: %s: %s", want.App, want.Name))
		case got[i].Status != checkPassed:
			problems = append(problems, fmt.Sprintf("failed: %s: %s", want.App, want.Name))
		}
	}
	if len(got) > len(required) {
		problems = append(problems, "there are results for checks that are not required")
	}
	return problems
}

// --- what the lane stands at ---------------------------------------------------

type laneStand struct{ Commit, Tree string }

// standOf is the commit a lane is on, and why it is not exactly that commit: files
// changed or added since. What git cannot answer is a problem, never a clean lane.
func standOf(lane Lane) (laneStand, []string) {
	var s laneStand
	var err error
	if s.Commit, err = run(lane.Path, "git", "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return s, []string{"the lane's commit could not be read: " + firstLine(err.Error())}
	}
	if s.Tree, err = run(lane.Path, "git", "rev-parse", "--verify", s.Commit+"^{tree}"); err != nil {
		return s, []string{"the lane's tree could not be read: " + firstLine(err.Error())}
	}
	status, err := run(lane.Path, "git", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return s, []string{"the lane's changes could not be read: " + firstLine(err.Error())}
	}
	if status == "" {
		return s, nil
	}
	lines := strings.Split(status, "\n")
	shown := lines
	if len(shown) > 5 {
		shown = append(slices.Clone(shown[:5]), "…")
	}
	for i := range shown {
		shown[i] = strings.TrimSpace(shown[i])
	}
	return s, []string{fmt.Sprintf("the checkout is not a clean commit, %d uncommitted: %s", len(lines), strings.Join(shown, ", "))}
}

// --- what is required ------------------------------------------------------------

type checkPlan struct {
	Base string
	Cfg  RepoConfig
	Apps []App
	// Lines are the required checks in the order they run, none run yet.
	Lines []CheckLine
}

// strictPlan reads what the base commit requires, and says what the lane's commit
// changed about it: a check dropped, added or reworded, an acceptance file touched.
func strictPlan(lane Lane, baseRef, only string, all bool) (checkPlan, []string) {
	var plan checkPlan
	base, err := strictBase(lane, baseRef)
	if err != nil {
		return plan, []string{err.Error()}
	}
	plan.Base = base
	if plan.Cfg, err = configAt(lane, base); err != nil {
		return plan, []string{"the base commit: " + err.Error()}
	}
	own, err := configAt(lane, "HEAD")
	if err != nil {
		return plan, []string{"the lane's commit: " + err.Error()}
	}

	switch {
	case only != "":
		app := plan.Cfg.app(only)
		if app == nil {
			return plan, []string{fmt.Sprintf("no app %q in the base commit's kitt.toml", only)}
		}
		plan.Apps = []App{*app}
	case all:
		plan.Apps = plan.Cfg.Apps
	default:
		out, err := run(lane.Path, "git", "diff", "--name-only", "--no-renames", base, "HEAD")
		if err != nil {
			return plan, []string{"the lane's diff could not be read: " + firstLine(err.Error())}
		}
		plan.Apps = appsOf(strings.Split(out, "\n"), plan.Cfg)
	}
	plan.Lines = plannedLines(lane, plan.Cfg, plan.Apps, only == "")

	var problems []string
	if len(plan.Lines) == 0 {
		problems = append(problems, "no required checks: the base commit's kitt.toml has none for "+orText(only, "what is checked"))
	}
	for _, app := range plan.Apps {
		mine := own.app(app.Name)
		if mine == nil {
			problems = append(problems, fmt.Sprintf("the lane's kitt.toml no longer has the app %s", app.Name))
			continue
		}
		problems = append(problems, changedChecks(app.Name, app.Checks, mine.Checks)...)
	}
	if only == "" {
		problems = append(problems, changedChecks("repo", plan.Cfg.Checks, own.Checks)...)
		for _, app := range own.Apps {
			if plan.Cfg.app(app.Name) == nil && len(app.Checks) > 0 {
				problems = append(problems, fmt.Sprintf("the app %s is not in the base commit's kitt.toml: nothing says what it requires", app.Name))
			}
		}
	}
	for _, line := range plan.Lines {
		if warning := semicolonWarning(runtime.GOOS, line.Name); warning != "" {
			problems = append(problems, "part of a check would not run: "+strings.TrimPrefix(warning, "warning: "))
		}
	}
	return plan, append(problems, acceptanceProblems(lane, base, plan.Cfg.Acceptance)...)
}

// plannedLines are the check lines of these apps, and the repo's own, not run yet.
func plannedLines(lane Lane, cfg RepoConfig, apps []App, repo bool) []CheckLine {
	var lines []CheckLine
	add := func(label string, written []string, app App) {
		for _, line := range written {
			lines = append(lines, CheckLine{App: label, Name: line, Command: cfg.shown(line, app, lane), Status: checkNotRun})
		}
	}
	for _, app := range apps {
		add(app.Name, app.Checks, app)
	}
	if repo {
		add("repo", cfg.Checks, App{})
	}
	return lines
}

func changedChecks(label string, required, own []string) []string {
	var problems []string
	for _, line := range required {
		if !slices.Contains(own, line) {
			problems = append(problems, fmt.Sprintf("the lane removed or changed the required check %s: %s", label, line))
		}
	}
	for _, line := range own {
		if !slices.Contains(required, line) {
			problems = append(problems, fmt.Sprintf("the lane has a check the base commit does not: %s: %s", label, line))
		}
	}
	return problems
}

// strictBase is the commit that says what is required: the one named, which the
// lane has to be built on, else where the lane left its base branch.
func strictBase(lane Lane, ref string) (string, error) {
	if ref != "" {
		if strings.HasPrefix(ref, "-") {
			return "", fail("%q is no commit", ref)
		}
		base, err := run(lane.Path, "git", "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return "", fail("the base %s is not a commit here: git fetch it", ref)
		}
		if _, err := run(lane.Path, "git", "merge-base", "--is-ancestor", base, "HEAD"); err != nil {
			return "", fail("the lane is not built on the base %s", ref)
		}
		return base, nil
	}
	name := shipBase(lane, loadRepoConfig(lane.Main, lane.Path), "")
	for _, branch := range []string{"refs/remotes/origin/" + name, "refs/heads/" + name} {
		if _, err := run(lane.Path, "git", "rev-parse", "--verify", "--quiet", branch); err != nil {
			continue
		}
		base, err := run(lane.Path, "git", "merge-base", "HEAD", branch)
		if err != nil {
			return "", fail("the lane and %s have no commit in common here (a shallow clone?): name one with --base", name)
		}
		return base, nil
	}
	return "", fail("the base branch %s is not here: git fetch it, or name a commit with --base", name)
}

// configAt is the kitt.toml of a commit. One kept in kitt's home, or detected, is
// of no commit, so nothing is required by it.
func configAt(lane Lane, commit string) (RepoConfig, error) {
	var cfg RepoConfig
	text, err := run(lane.Path, "git", "show", commit+":kitt.toml")
	if err != nil {
		return cfg, fail("it has no kitt.toml, which says what is required")
	}
	meta, err := toml.Decode(text, &cfg)
	if err != nil {
		return cfg, fail("its kitt.toml does not load: %s", firstLine(err.Error()))
	}
	cfg.DBErr = checkDB(cfg.DB, meta)
	cfg.TrackerErr = checkTracker(&cfg.Tracker, meta)
	if cfg.Base == "" {
		cfg.Base = detectBase(lane.Main)
	}
	return cfg, nil
}

// acceptanceProblems are the acceptance files the lane's commit changed, and paths
// of the list that name nothing: a typo would protect nothing without a word.
func acceptanceProblems(lane Lane, base string, paths []string) []string {
	var problems []string
	for _, path := range paths {
		found, err := run(lane.Path, "git", "--literal-pathspecs", "ls-tree", "-r", "--name-only", base, "--", path)
		if err != nil || found == "" {
			problems = append(problems, fmt.Sprintf("acceptance names %q, which is not in the base commit", path))
			continue
		}
		changed, err := run(lane.Path, "git", "--literal-pathspecs", "diff", "--name-only", "--no-renames", base, "HEAD", "--", path)
		if err != nil {
			problems = append(problems, "the acceptance files could not be compared: "+firstLine(err.Error()))
		} else if changed != "" {
			problems = append(problems, "the lane changed acceptance files: "+strings.Join(strings.Split(changed, "\n"), ", "))
		}
	}
	return problems
}

func setupOf(lane Lane, app App, ok bool) CheckSetup {
	switch {
	case !ok:
		return CheckSetup{App: app.Name, Status: checkFailed}
	case lane.IsMain || app.Shared || len(app.Setup) == 0:
		return CheckSetup{App: app.Name, Status: checkNotRun}
	}
	return CheckSetup{App: app.Name, Status: "ok"}
}

// --- does a report still hold ----------------------------------------------------

func verifyCommand(lane Lane, opts map[string]string, asJSON bool) error {
	var r CheckReport
	problems := []string{}
	if err := readJSON(opts["verify"], &r); err != nil {
		problems = append(problems, "the report cannot be read: "+err.Error())
	} else {
		problems = append(problems, verifyReport(lane, r)...)
		if id := opts["run-id"]; id != "" && id != r.RunID {
			problems = append(problems, fmt.Sprintf("the report is of run %s, not %s", r.RunID, id))
		}
		if app, ok := opts["app"]; ok && app != r.App {
			problems = append(problems, fmt.Sprintf("the report is of the app %q, not %q", r.App, app))
		} else if _, all := opts["all"]; all && !ok && (!r.All || r.App != "") {
			problems = append(problems, "the report is not of every app")
		}
		if ref := opts["base"]; ref != "" {
			if base, err := strictBase(lane, ref); err != nil {
				problems = append(problems, err.Error())
			} else if base != r.Base {
				problems = append(problems, fmt.Sprintf("the report is against the base %s, not %s", short(r.Base), short(base)))
			}
		}
	}
	if asJSON {
		data, _ := json.MarshalIndent(map[string]any{"v": checkReportVersion, "ok": len(problems) == 0, "run_id": r.RunID, "base": r.Base, "commit": r.Commit, "tree": r.Tree, "problems": problems}, "", "  ")
		fmt.Println(string(data))
	} else {
		for _, problem := range problems {
			fmt.Printf("✗ %s\n", problem)
		}
	}
	if len(problems) > 0 {
		return fail("the check report does not hold")
	}
	if !asJSON {
		fmt.Printf("✓ run %s holds for commit %s\n", r.RunID, short(r.Commit))
	}
	return nil
}

// verifyReport says why a report does not stand for the lane as it is now; an
// export asks it before it calls anything checked. What is required is read again
// from the base commit, not taken from the report.
func verifyReport(lane Lane, r CheckReport) []string {
	if r.V != checkReportVersion || !r.Strict {
		return []string{"not the report of a kitt check --strict --json this kitt reads"}
	}
	var problems []string
	if !r.OK || len(r.Problems) > 0 {
		problems = append(problems, "the run did not pass")
	}
	now, nowProblems := standOf(lane)
	problems = append(problems, nowProblems...)
	if now.Commit != r.Commit || now.Tree != r.Tree {
		problems = append(problems, fmt.Sprintf("the code changed since: checked %s, now %s", short(r.Commit), short(now.Commit)))
	}
	if r.Base == "" {
		return append(problems, "the report names no base commit")
	}
	plan, planProblems := strictPlan(lane, r.Base, r.App, r.All)
	problems = append(problems, planProblems...)
	if len(planProblems) == 0 {
		problems = append(problems, linesProblems(plan.Lines, r.Checks)...)
	}
	return problems
}

// --- a failed line's output ------------------------------------------------------

var (
	urlLogin   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s/@"']+@`)
	secretName = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|DATABASE_URL|DSN)`)
)

// cleanOutput is the end of a command's output, fit to be kept and passed on: no
// colours or control characters, no login in a URL, and no value of an environment
// variable that is named like a secret.
func cleanOutput(text string) string {
	text = ansi.Strip(strings.ToValidUTF8(text, "?"))
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	var secrets []string
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); len(value) >= 8 && secretName.MatchString(name) {
			secrets = append(secrets, value)
		}
	}
	// The longest first: one may hold another.
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	for _, value := range secrets {
		text = strings.ReplaceAll(text, value, "[hidden]")
	}
	text = urlLogin.ReplaceAllString(text, "${1}[hidden]@")

	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	out := []rune(strings.Join(lines, "\n"))
	if len(out) > 4000 {
		out = append([]rune("…"), out[len(out)-4000:]...)
	}
	return string(out)
}
