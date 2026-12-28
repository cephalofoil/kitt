package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// strictWorld is a repo whose base asks for a lint, a typecheck and a unit test of
// the app web, and a lane made from it.
type strictWorld struct {
	*laneWorld
	lane Lane
	ran  string // a file each check of the standard set writes when it runs
}

func strictToml(setup string, checks ...string) string {
	text := "base = \"main\"\nacceptance = [\"suite\"]\nchecks = [" + tomlLine("print", "repo-wide") + "]\n[[app]]\nname = \"web\"\nkind = \"web\"\ndir = \"web\"\n"
	if setup != "" {
		text += "setup = [" + setup + "]\n"
	}
	return text + "checks = [" + strings.Join(checks, ", ") + "]\n"
}

func threeChecks() []string {
	return []string{tomlLine("print", "lint"), tomlLine("print", "typecheck"), tomlLine("print", "unit")}
}

func newStrictWorld(t *testing.T, kittToml string) *strictWorld {
	t.Helper()
	w := newLaneWorld(t)
	writeIn(t, w.repo, "kitt.toml", kittToml)
	writeIn(t, w.repo, "web/app.txt", "one\n")
	writeIn(t, w.repo, "suite/cases.txt", "A\n")
	commitAll(t, w.repo)
	git(t, w.repo, "push", "-q", "origin", "main")
	if err := w.new("fix", "--branch", "fix"); err != nil {
		t.Fatal(err)
	}
	lane, err := findLane("fix")
	if err != nil {
		t.Fatal(err)
	}
	writeIn(t, lane.Path, "web/app.txt", "two\n")
	commitAll(t, lane.Path)
	return &strictWorld{laneWorld: w, lane: lane}
}

func writeIn(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "work")
}

// checkJSON runs `kitt check` as a program would read it: stdout alone has to be the JSON.
func checkJSON(t *testing.T, args ...string) (CheckReport, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	out, err := os.Create(filepath.Join(t.TempDir(), "out.json"))
	if err != nil {
		t.Fatal(err)
	}
	progress, err := os.Create(filepath.Join(t.TempDir(), "err.txt"))
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = out, progress
	runErr := cmdCheck(args)
	os.Stdout, os.Stderr = oldOut, oldErr
	out.Close()
	progress.Close()
	data, _ := os.ReadFile(out.Name())
	var r CheckReport
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("stdout is not JSON alone: %v (%v)\n%s", err, runErr, data)
	}
	return r, runErr
}

func statuses(r CheckReport) string {
	var out []string
	for _, c := range r.Checks {
		out = append(out, c.Status)
	}
	return strings.Join(out, " ")
}

func TestStrictPassesWhenEveryRequiredCheckRan(t *testing.T) {
	w := newStrictWorld(t, strictToml(tomlLine("print", "installing"), threeChecks()...))
	r, err := checkJSON(t, "fix", "--all", "--app", "web", "--strict", "--json", "--run-id", "portions-a01")
	if err != nil || !r.OK || statuses(r) != "passed passed passed" || len(r.Problems) != 0 {
		t.Fatalf("%v %+v", err, r)
	}
	if r.RunID != "portions-a01" || r.Commit != w.out(w.lane.Path, "rev-parse", "HEAD") || r.Tree != w.out(w.lane.Path, "rev-parse", "HEAD^{tree}") || r.Base != w.out(w.repo, "rev-parse", "origin/main") {
		t.Fatalf("%+v", r)
	}
	if r.Checks[0].App != "web" || r.Checks[0].Name != line("print", "lint") || r.Checks[0].Command == "" || r.Setup[0].Status != "ok" {
		t.Fatalf("%+v", r)
	}
	// Without --app the repo's own checks are required too, and a run without an id gets one.
	r, err = checkJSON(t, "fix", "--all", "--strict", "--json")
	if err != nil || len(r.Checks) != 4 || r.Checks[3].App != "repo" || !runIDPattern.MatchString(r.RunID) {
		t.Fatalf("%v %+v", err, r)
	}
	// The apps the lane touched.
	if r, err = checkJSON(t, "fix", "--strict", "--json"); err != nil || len(r.Checks) != 4 {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestStrictRefuses(t *testing.T) {
	good := strictToml("", threeChecks()...)
	for name, c := range map[string]struct {
		toml   string
		change func(t *testing.T, w *strictWorld)
		args   []string
		status string
		says   string
	}{
		"an unknown app": {toml: good, args: []string{"--app", "wbe"}, says: `no app "wbe"`},
		"no checks":      {toml: strictToml(""), says: "no required checks"},
		"a red test": {toml: strictToml("", tomlLine("print", "lint"), tomlLine("print", "boom", "exit", "3"), tomlLine("print", "unit")),
			status: "passed failed passed", says: "failed: web: "},
		"a command that is not there": {toml: strictToml("", "'kitt-no-such-program'"), status: "failed", says: "failed: web: kitt-no-such-program"},
		"a failed setup":              {toml: strictToml(tomlLine("exit", "1"), threeChecks()...), status: "not_run not_run not_run", says: "the setup of web failed"},
		"a removed check": {toml: good, status: "not_run not_run not_run", says: "removed or changed the required check web: ",
			change: func(t *testing.T, w *strictWorld) {
				writeIn(t, w.lane.Path, "kitt.toml", strictToml("", threeChecks()[:2]...))
				commitAll(t, w.lane.Path)
			}},
		"a removed app": {toml: good, status: "not_run not_run not_run", says: "no longer has the app web",
			change: func(t *testing.T, w *strictWorld) {
				writeIn(t, w.lane.Path, "kitt.toml", "base = \"main\"\n")
				commitAll(t, w.lane.Path)
			}},
		"no kitt.toml in the lane": {toml: good, says: "the lane's commit: it has no kitt.toml",
			change: func(t *testing.T, w *strictWorld) {
				git(t, w.lane.Path, "rm", "-q", "kitt.toml")
				commitAll(t, w.lane.Path)
			}},
		"a changed acceptance suite": {toml: good, status: "not_run not_run not_run", says: "changed acceptance files: suite/cases.txt",
			change: func(t *testing.T, w *strictWorld) {
				writeIn(t, w.lane.Path, "suite/cases.txt", "none\n")
				commitAll(t, w.lane.Path)
			}},
		"an acceptance path that names nothing": {toml: strings.Replace(good, `"suite"`, `"siute"`, 1), status: "not_run not_run not_run", says: `"siute", which is not in the base`},
		"uncommitted work": {toml: good, status: "not_run not_run not_run", says: "not a clean commit",
			change: func(t *testing.T, w *strictWorld) { writeIn(t, w.lane.Path, "web/new.txt", "x") }},
		"a base the lane is not built on": {toml: good, args: []string{"--app", "web", "--base", "origin/main"}, says: "not built on the base",
			change: func(t *testing.T, w *strictWorld) {
				writeIn(t, w.repo, "later.txt", "x")
				commitAll(t, w.repo)
				git(t, w.repo, "push", "-q", "origin", "main")
			}},
		"a check that changes the code": {toml: strictToml("", tomlLine("write", "app.txt", "three")), status: "passed", says: "after the run: the checkout is not a clean commit"},
		"a check that commits":          {toml: strictToml("", "'git commit -q --allow-empty -m sneaky'"), status: "passed", says: "the commit changed during the run"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newStrictWorld(t, c.toml)
			// A green result the lane had before must not stand in for anything.
			_ = updateState(func(s *State) { s.laneEntry(w.lane).Checks = &CheckResult{Passed: 3} })
			if c.change != nil {
				c.change(t, w)
			}
			args := c.args
			if args == nil {
				args = []string{"--app", "web"}
			}
			r, err := checkJSON(t, append([]string{"fix", "--all", "--strict", "--json"}, args...)...)
			if err == nil || r.OK {
				t.Fatalf("passed: %+v", r)
			}
			if statuses(r) != c.status || !strings.Contains(strings.Join(r.Problems, "\n"), c.says) {
				t.Fatalf("%q %q", statuses(r), r.Problems)
			}
			if why := verifyReport(w.lane, r); len(why) == 0 {
				t.Fatal("a report that did not pass holds")
			}
		})
	}
}

func TestCheckRefusesOptionsThatWouldRunThePlainCheck(t *testing.T) {
	newStrictWorld(t, strictToml("", threeChecks()...))
	for _, args := range [][]string{
		{"fix", "--all", "--app", "--strict"},
		{"fix", "--all", "--app=", "--strict"},
		{"fix", "--strict", "--base="},
		{"fix", "--strict", "--run-id", "Not An Id"},
		{"fix", "--base", "origin/main"},
		{"fix", "--strict", "--verify", "x.json"},
	} {
		if err := cmdCheck(args); err == nil {
			t.Errorf("%v passed", args)
		}
	}
}

func TestVerifyHoldsOnlyForTheCheckedCode(t *testing.T) {
	w := newStrictWorld(t, strictToml("", threeChecks()...))
	r, err := checkJSON(t, "fix", "--app", "web", "--strict", "--json", "--run-id", "a01")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(w.root, "run.json")
	save := func(r CheckReport) {
		if err := writeJSON(file, r); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(args ...string) error {
		_, err := checkJSON(t, append([]string{"fix", "--json", "--verify", file}, args...)...)
		return err
	}
	save(r)
	if err := verify("--app", "web", "--run-id", "a01", "--base", "origin/main"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--run-id", "a02"}, {"--app", "api"}, {"--all"}, {"--base", "HEAD"}} {
		if verify(args...) == nil {
			t.Errorf("holds for %v", args)
		}
	}
	for name, change := range map[string]func(r *CheckReport){
		"a dropped result": func(r *CheckReport) { r.Checks = r.Checks[:2] },
		"a failed result":  func(r *CheckReport) { r.Checks[1].Status = checkFailed },
		"a plain run":      func(r *CheckReport) { r.Strict = false },
		"no base":          func(r *CheckReport) { r.Base = "" },
	} {
		changed := r
		changed.Checks = slices.Clone(r.Checks)
		change(&changed)
		if len(verifyReport(w.lane, changed)) == 0 {
			t.Errorf("%s holds", name)
		}
	}

	writeIn(t, w.lane.Path, "web/app.txt", "three\n")
	if verify() == nil {
		t.Fatal("holds over an uncommitted change")
	}
	commitAll(t, w.lane.Path)
	if verify() == nil {
		t.Fatal("holds for a later commit")
	}
	git(t, w.lane.Path, "reset", "-q", "--hard", r.Commit)
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	writeIn(t, w.lane.Path, "suite/cases.txt", "none\n")
	commitAll(t, w.lane.Path)
	if why := strings.Join(verifyReport(w.lane, r), "\n"); !strings.Contains(why, "changed acceptance files") {
		t.Fatal(why)
	}
	if verifyCommand(w.lane, map[string]string{"verify": filepath.Join(w.root, "none.json")}, true) == nil {
		t.Fatal("a missing report holds")
	}
}

// The plain check stays what it was: the lane's own kitt.toml, uncommitted work and
// a failed setup do not stop it, an unknown app has nothing to run.
func TestPlainCheckIsUnchanged(t *testing.T) {
	w := newStrictWorld(t, strictToml(tomlLine("exit", "1"), threeChecks()...))
	writeIn(t, w.lane.Path, "kitt.toml", strictToml(tomlLine("exit", "1"), threeChecks()[:1]...))
	var err error
	out := captureBoth(t, func() { err = cmdCheck([]string{"fix", "--app", "web"}) })
	if err != nil || !strings.Contains(out, "✓ web      "+line("print", "lint")) || strings.Contains(out, "commit") {
		t.Fatalf("%v\n%s", err, out)
	}
	out = captureBoth(t, func() { err = cmdCheck([]string{"fix", "--app", "nope"}) })
	if err != nil || !strings.Contains(out, "no checks to run") {
		t.Fatalf("%v\n%s", err, out)
	}
	r, err := checkJSON(t, "fix", "--app", "web", "--json")
	if err != nil || !r.OK || r.Strict || statuses(r) != "passed" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestFailedCheckOutputIsClean(t *testing.T) {
	t.Setenv("SOME_API_TOKEN", "tok-1234567890")
	t.Setenv("KITT_TEST_COLOR", "\x1b[31mred\x1b[0m postgres://u:hunter2@db/x")
	newStrictWorld(t, strictToml("", tomlLine("env", "KITT_TEST_COLOR", "env", "SOME_API_TOKEN", "exit", "2")))
	r, err := checkJSON(t, "fix", "--app", "web", "--strict", "--json")
	if err == nil || len(r.Checks) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if got := r.Checks[0].Error; got != "red postgres://[hidden]@db/x\n[hidden]" {
		t.Fatalf("%q", got)
	}
}
