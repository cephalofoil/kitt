package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- config ------------------------------------------------------------------------

func TestTestAndShipConfig(t *testing.T) {
	cfg := configFrom(t, "[test]\nunit = [\"bun test\"]\ndb = [\"bun run test:db\"]\ne2e = [\"maestro test\"]\n[ship]\nbody = \"Closes {ticket}\"\ntitle = \"{ticket}: {title}\"\n")
	if cfg.TestErr != nil || cfg.ShipErr != nil {
		t.Fatalf("%v %v", cfg.TestErr, cfg.ShipErr)
	}
	if len(cfg.Test.Unit) != 1 || cfg.Test.DB[0] != "bun run test:db" || cfg.Test.E2E[0] != "maestro test" || cfg.Ship.Body != "Closes {ticket}" || cfg.Ship.Title != "{ticket}: {title}" {
		t.Fatalf("%+v %+v", cfg.Test, cfg.Ship)
	}
	if bad := configFrom(t, "[test]\nunit = [\"x\"]\nintegration = [\"y\"]\n"); bad.TestErr == nil || !strings.Contains(bad.TestErr.Error(), "integration") || !strings.Contains(bad.TestErr.Error(), "[test]") {
		t.Fatalf("unknown [test] key: %v", bad.TestErr)
	}
	if bad := configFrom(t, "[ship]\nbody = \"x\"\nready = true\n"); bad.ShipErr == nil || !strings.Contains(bad.ShipErr.Error(), "ready") || !strings.Contains(bad.ShipErr.Error(), "[ship]") {
		t.Fatalf("unknown [ship] key: %v", bad.ShipErr)
	}
}

// --- kitt test -----------------------------------------------------------------------

func testLane(t *testing.T, toml string) (Lane, RepoConfig) {
	t.Helper()
	noHerdr(t)
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	writeToml(t, dir, "name = \"example-app\"\nbase = \"main\"\n"+toml)
	lane := Lane{Repo: "r", Main: dir, Path: dir, Name: "one", Slot: 2, Managed: true}
	return lane, loadRepoConfig(dir, dir)
}

func TestTestLayerFromFlags(t *testing.T) {
	for args, want := range map[string]string{"": "unit", "--unit": "unit", "--db": "db", "--e2e": "e2e", "--changed": "changed"} {
		_, opts := flags(strings.Fields(args), "unit", "db", "e2e", "changed")
		got, err := testLayer(opts)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", args, got, err)
		}
	}
	_, opts := flags([]string{"--unit", "--db"}, "unit", "db", "e2e", "changed")
	if _, err := testLayer(opts); err == nil {
		t.Error("two layers at once is an error")
	}
}

func TestTestRunsTheLayersLinesFromTheLaneRoot(t *testing.T) {
	lane, cfg := testLane(t, "[test]\nunit = [\"echo {lane}-{slot} > unit.txt\", "+tomlLine()+"]\ne2e = [\"echo e2e > e2e.txt\"]\n")
	var out bytes.Buffer
	if err := runTests(&out, lane, cfg, "unit"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	data, _ := os.ReadFile(filepath.Join(lane.Path, "unit.txt"))
	if strings.TrimSpace(string(data)) != "one-2" || exists(filepath.Join(lane.Path, "e2e.txt")) {
		t.Fatalf("unit.txt %q, e2e ran %v", data, exists(filepath.Join(lane.Path, "e2e.txt")))
	}
	if strings.Count(out.String(), "✓ unit") != 2 || !strings.Contains(out.String(), "echo one-2 > unit.txt") {
		t.Fatalf("one line per test line, placeholders filled except {db:KEY}:\n%s", out.String())
	}
	if err := runTests(&out, lane, cfg, "e2e"); err != nil || !exists(filepath.Join(lane.Path, "e2e.txt")) {
		t.Fatalf("e2e: %v", err)
	}
}

func TestTestExitsNonZeroWhenALineFailsAndRunsTheRest(t *testing.T) {
	lane, cfg := testLane(t, "[test]\nunit = ["+tomlLine("print", "boom", "exit", "1")+", \"echo after > after.txt\"]\n")
	var out bytes.Buffer
	err := runTests(&out, lane, cfg, "unit")
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(out.String(), "✗ unit") || !strings.Contains(out.String(), "boom") || !exists(filepath.Join(lane.Path, "after.txt")) {
		t.Fatalf("%s", out.String())
	}
}

func TestTestWithNoLinesForTheLayerSaysSo(t *testing.T) {
	lane, cfg := testLane(t, "")
	err := runTests(&bytes.Buffer{}, lane, cfg, "unit")
	if err == nil || !strings.Contains(err.Error(), "no unit lines") || !strings.Contains(err.Error(), "[test]") {
		t.Fatalf("%v", err)
	}
}

func TestTestDBWithoutDBSection(t *testing.T) {
	lane, cfg := testLane(t, "[test]\ndb = [\"true\"]\n")
	err := runTests(&bytes.Buffer{}, lane, cfg, "db")
	if err == nil || !strings.Contains(err.Error(), "no [db] section") {
		t.Fatalf("%v", err)
	}
}

var testDBToml = "[db]\nkind = \"supabase\"\n[test]\ndb = [\"echo {db:DB_URL} > url.txt\", " + tomlLine() + "]\n"

func TestTestDBBringsTheDatabaseUpAndUsesItBeforeTheLines(t *testing.T) {
	lane, cfg := testLane(t, testDBToml)
	f := localFake()
	f.upNow = false
	useFake(t, f)
	// Another lane holds the database.
	setDBOwner(Lane{Repo: "r", Name: "other", Path: "/other"})

	var out bytes.Buffer
	if err := runTests(&out, lane, cfg, "db"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := strings.Join(mutating(f.calls), ","); got != "up,dump,reset" {
		t.Fatalf("calls %v: the database is brought up, then made this lane's", f.calls)
	}
	data, _ := os.ReadFile(filepath.Join(lane.Path, "url.txt"))
	if strings.TrimSpace(string(data)) != localDBURL {
		t.Fatalf("{db:DB_URL} was %q: the line ran before the database was ready", data)
	}
	if strings.Contains(out.String(), "pw@") || !strings.Contains(out.String(), "{db:DB_URL}") {
		t.Fatalf("a database value was printed, or the line was not echoed as written:\n%s", out.String())
	}
	if owner := loadState().DBOwner["r"]; owner.Name != "one" {
		t.Fatalf("owner %+v", owner)
	}
}

func TestTestDBLeavesAnOwnedCurrentDatabaseAlone(t *testing.T) {
	lane, cfg := testLane(t, testDBToml)
	f := localFake()
	useFake(t, f)
	setDBOwner(lane)
	if err := runTests(&bytes.Buffer{}, lane, cfg, "db"); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); len(got) != 0 {
		t.Fatalf("an owned database with nothing pending is not touched: %v", got)
	}
}

func TestTestDBUsesItWhenMigrationsArePending(t *testing.T) {
	lane, cfg := testLane(t, testDBToml)
	f := localFake()
	f.pend = []string{"20261129_new.sql"}
	useFake(t, f)
	setDBOwner(lane)
	if err := runTests(&bytes.Buffer{}, lane, cfg, "db"); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); got[len(got)-1] != "reset" {
		t.Fatalf("pending migrations mean use: %v", got)
	}
}

func TestTestDBNeverResetsAHostedTarget(t *testing.T) {
	lane, cfg := testLane(t, testDBToml)
	f := localFake()
	f.values = map[string]string{"DB_URL": "postgresql://postgres.abcdefgh:pw@aws-0-eu.pooler.supabase.com:5432/postgres"}
	useFake(t, f)
	setDBOwner(Lane{Repo: "r", Name: "other", Path: "/other"})
	var out bytes.Buffer
	err := runTests(&out, lane, cfg, "db")
	if err == nil || !strings.Contains(err.Error(), "not local") {
		t.Fatalf("%v", err)
	}
	if got := mutating(f.calls); len(got) != 0 || exists(filepath.Join(lane.Path, "url.txt")) {
		t.Fatalf("a hosted database is never reset and no line runs against it: %v", got)
	}
}

func TestTestDBOwnedByAnotherLaneWithoutResetLineStops(t *testing.T) {
	lane, cfg := testLane(t, testDBToml)
	f := localFake()
	f.noReset = true
	useFake(t, f)
	setDBOwner(Lane{Repo: "r", Name: "other", Path: "/other"})
	err := runTests(&bytes.Buffer{}, lane, cfg, "db")
	if err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatalf("%v", err)
	}
}

func TestTestChangedRunsTheTouchedAppsChecksNotTheRepos(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, `[[app]]
name = "web"
kind = "web"
dir = "web"
checks = ["echo web > web-ran.txt"]
[[app]]
name = "api"
kind = "backend"
dir = "api"
checks = ["echo api > api-ran.txt"]
`)
	if err := w.new("a-slice"); err != nil {
		t.Fatal(err)
	}
	path := w.lanePath("a-slice")
	if err := os.MkdirAll(filepath.Join(path, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "web", "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	lane, err := findLane(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	cfg.Checks = []string{"echo repo > repo-ran.txt"}
	var out bytes.Buffer
	if err := runTests(&out, lane, cfg, "changed"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !exists(filepath.Join(path, "web", "web-ran.txt")) || exists(filepath.Join(path, "api", "api-ran.txt")) || exists(filepath.Join(path, "repo-ran.txt")) {
		t.Fatalf("only the touched app's checks, from its dir:\n%s", out.String())
	}
}

// --- kitt ship -------------------------------------------------------------------------

type shipFake struct {
	calls    []string
	head     string
	remote   string
	ancestor bool
	pushErr  error
	prs      string
	subject  string
	body     string
	title    string
	base     string
	prURL    string
	dirty    string
}

func newShipFake() *shipFake {
	return &shipFake{head: "aaaa", prs: "[]", subject: "feat: the last commit", ancestor: true, prURL: "https://github.com/o/r/pull/7"}
}

func (f *shipFake) count(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *shipFake) exec(dir, name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.HasPrefix(line, "git status --porcelain"):
		return f.dirty, nil
	case line == "git rev-parse HEAD":
		return f.head, nil
	case strings.HasPrefix(line, "git log -1"):
		return f.subject, nil
	case strings.HasPrefix(line, "git ls-remote"):
		if f.remote == "" {
			return "", nil
		}
		return f.remote + "\trefs/heads/x", nil
	case strings.HasPrefix(line, "git merge-base --is-ancestor"):
		if !f.ancestor {
			return "", errors.New("not an ancestor")
		}
	case strings.HasPrefix(line, "git push"):
		return "", f.pushErr
	case strings.HasPrefix(line, "gh pr list"):
		return f.prs, nil
	case strings.HasPrefix(line, "gh pr create"):
		for i, a := range args {
			switch a {
			case "--body-file":
				data, _ := os.ReadFile(args[i+1])
				f.body = string(data)
			case "--title":
				f.title = args[i+1]
			case "--base":
				f.base = args[i+1]
			}
		}
		return f.prURL, nil
	}
	return "", nil
}

// useShip installs the fake git and gh, the checks' result and the lane's current tree.
func useShip(t *testing.T, f *shipFake, result CheckResult, report, tree string) {
	t.Helper()
	oldExec, oldCheck, oldTree := shipExec, shipCheck, shipTreeOf
	shipExec = f.exec
	shipCheck = func(Lane) (CheckResult, string) { return result, report }
	shipTreeOf = func(string) string { return tree }
	t.Cleanup(func() { shipExec, shipCheck, shipTreeOf = oldExec, oldCheck, oldTree })
}

const greenReport = "✓ web      bun test  1.2s\n✓ repo     steig lint  0.4s\n"

func greenResult() CheckResult { return CheckResult{Passed: 2} }

func shipLaneFor(t *testing.T, toml string, state LaneState) Lane {
	t.Helper()
	lane, _ := testLane(t, toml)
	lane.Branch = "user/eng-1-x"
	state.Path = lane.Path
	lane.State = &state
	return lane
}

func TestShipOpensOneDraftPRAfterOnePush(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1", Title: "Fix login", URL: "https://linear.app/x/ENG-1"})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "tree1")
	var out bytes.Buffer
	if err := shipLane(&out, lane, map[string]string{}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if f.count("git push") != 1 || f.calls[indexOf(f.calls, "git push -u origin user/eng-1-x")] == "" {
		t.Fatalf("exactly one push of the branch: %v", f.calls)
	}
	if f.count("gh pr create") != 1 || f.count("gh pr ready") != 0 {
		t.Fatalf("one create, never ready: %v", f.calls)
	}
	if indexOf(f.calls, "git push -u origin user/eng-1-x") > indexOfPrefix(f.calls, "gh pr create") {
		t.Fatalf("the push comes first: %v", f.calls)
	}
	create := f.calls[indexOfPrefix(f.calls, "gh pr create")]
	if !strings.Contains(create, "--draft") || f.base != "main" || f.title != "feat: the last commit" {
		t.Fatalf("%s base %q title %q", create, f.base, f.title)
	}
	if strings.Contains(f.body, "Proof") {
		t.Errorf("a lane without a proof says nothing of one:\n%s", f.body)
	}
	for _, want := range []string{"Closes ENG-1", "✓ web      bun test"} {
		if !strings.Contains(f.body, want) {
			t.Errorf("the body lacks %q:\n%s", want, f.body)
		}
	}
	if !strings.Contains(out.String(), f.prURL) {
		t.Errorf("the PR's address is printed:\n%s", out.String())
	}
}

func TestShipGitHubIssueCloses(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Issue: 412, Title: "Empty state"})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.body, "Closes #412") {
		t.Fatalf("%s", f.body)
	}
}

func TestShipStackedLaneTargetsItsParentBranch(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-2", Base: "user/eng-1-parent"})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if f.base != "user/eng-1-parent" {
		t.Fatalf("base %q", f.base)
	}
	fork := shipLaneFor(t, "", LaneState{ForkOf: "a", ForkBranch: "user/parent"})
	f = newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, fork, map[string]string{}); err != nil || f.base != "user/parent" {
		t.Fatalf("a fork targets its lane's branch: %q %v", f.base, err)
	}
}

func TestShipTemplatesFromKittToml(t *testing.T) {
	lane := shipLaneFor(t, "[ship]\ntitle = \"{ticket}: {title}\"\nbody = \"Closes {ticket}\\n\\n{url} on {branch}\\n\\n## Exceptions\\n\\n{checks}\\n{proof}\"\n",
		LaneState{Ticket: "ENG-1", Title: "Fix login", URL: "https://linear.app/x/ENG-1"})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if f.title != "ENG-1: Fix login" {
		t.Fatalf("title %q", f.title)
	}
	for _, want := range []string{"Closes ENG-1", "https://linear.app/x/ENG-1 on user/eng-1-x", "## Exceptions", "bun test", "no proof"} {
		if !strings.Contains(f.body, want) {
			t.Errorf("the body lacks %q:\n%s", want, f.body)
		}
	}
	if strings.Contains(f.body, "{") {
		t.Errorf("a placeholder was left:\n%s", f.body)
	}
}

func proofOf(status, tree, note string) *ProofState {
	return &ProofState{Status: status, Tree: tree, Shots: 3, Note: note, Started: time.Now().Add(-2 * time.Hour), Ended: time.Now().Add(-time.Hour)}
}

func TestShipRefusesWhatIsRedStaleOrFailed(t *testing.T) {
	cases := map[string]struct {
		result CheckResult
		proof  *ProofState
		want   string
	}{
		"a red check":        {CheckResult{Passed: 1, Failed: []string{"web: bun test"}}, nil, "1 of 2 checks failed"},
		"a failed proof":     {greenResult(), proofOf("fail", "t", "the list is empty"), "proof failed"},
		"a stale proof":      {greenResult(), proofOf("pass", "old", ""), "proof is stale"},
		"a proof still open": {greenResult(), proofOf("running", "t", ""), "still running"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1", Proof: tc.proof})
			f := newShipFake()
			useShip(t, f, tc.result, "✗ web  bun test\n", "t")
			err := shipLane(&bytes.Buffer{}, lane, map[string]string{})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "--force") {
				t.Fatalf("%v, want %q and a word on --force", err, tc.want)
			}
			if f.count("git push") != 0 || f.count("gh pr") != 0 {
				t.Fatalf("a refusal pushes and opens nothing: %v", f.calls)
			}
		})
	}
}

func TestShipTakesACurrentPassedProofAndNamesIt(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1", Proof: proofOf("pass", "t", "plan week shows 5 sessions")})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pass", "3 shots", "plan week shows 5 sessions", "ago"} {
		if !strings.Contains(f.body, want) {
			t.Errorf("the body lacks %q:\n%s", want, f.body)
		}
	}
}

func TestShipForceShipsAndSaysWhy(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1", Proof: proofOf("pass", "old", "")})
	f := newShipFake()
	useShip(t, f, CheckResult{Passed: 1, Failed: []string{"web: bun test"}}, "✗ web  bun test\n", "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{"force": "true"}); err != nil {
		t.Fatal(err)
	}
	if f.count("git push") != 1 || f.count("gh pr create") != 1 || f.count("gh pr ready") != 0 {
		t.Fatalf("%v", f.calls)
	}
	if !strings.Contains(f.body, "shipped with --force: ") || !strings.Contains(f.body, "checks failed") || !strings.Contains(f.body, "proof is stale") {
		t.Fatalf("the body names what was forced past:\n%s", f.body)
	}
}

func TestShipDryRunTouchesNothing(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1"})
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	var out bytes.Buffer
	if err := shipLane(&out, lane, map[string]string{"dry-run": "true"}); err != nil {
		t.Fatal(err)
	}
	if f.count("git push") != 0 || f.count("gh pr create") != 0 || !strings.Contains(out.String(), "Closes ENG-1") {
		t.Fatalf("%v\n%s", f.calls, out.String())
	}
}

func TestShipWithAPRAlreadyOpenedPushesOnlyWhenAhead(t *testing.T) {
	existing := `[{"number":7,"url":"https://github.com/o/r/pull/7","isDraft":true}]`
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1"})

	// Up to date: nothing is pushed, no second PR.
	f := newShipFake()
	f.prs, f.remote = existing, "aaaa"
	useShip(t, f, greenResult(), greenReport, "t")
	var out bytes.Buffer
	if err := shipLane(&out, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if f.count("git push") != 0 || f.count("gh pr create") != 0 || !strings.Contains(out.String(), "already") || !strings.Contains(out.String(), "pull/7") {
		t.Fatalf("%v\n%s", f.calls, out.String())
	}

	// Ahead: one push, still no second PR.
	f = newShipFake()
	f.prs, f.remote = existing, "bbbb"
	useShip(t, f, greenResult(), greenReport, "t")
	out.Reset()
	if err := shipLane(&out, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if f.count("git push") != 1 || f.count("gh pr create") != 0 || f.count("gh pr ready") != 0 {
		t.Fatalf("%v", f.calls)
	}

	// Diverged: never pushed.
	f = newShipFake()
	f.prs, f.remote, f.ancestor = existing, "bbbb", false
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err == nil || !strings.Contains(err.Error(), "diverged") || f.count("git push") != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
}

func TestShipReadyIsTheOnlyWayToReady(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1"})

	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	err := shipLane(&bytes.Buffer{}, lane, map[string]string{"ready": "true"})
	if err == nil || !strings.Contains(err.Error(), "no pull request") || f.count("gh pr ready") != 0 || f.count("git push") != 0 {
		t.Fatalf("--ready needs an existing PR: %v %v", err, f.calls)
	}

	f = newShipFake()
	f.prs = `[{"number":7,"url":"https://github.com/o/r/pull/7","isDraft":true}]`
	useShip(t, f, CheckResult{Failed: []string{"x"}}, "", "t")
	var out bytes.Buffer
	if err := shipLane(&out, lane, map[string]string{"ready": "true"}); err != nil {
		t.Fatal(err)
	}
	if f.count("gh pr ready 7") != 1 || f.count("git push") != 0 || f.count("gh pr create") != 0 || !strings.Contains(out.String(), "ready") {
		t.Fatalf("%v\n%s", f.calls, out.String())
	}
}

func indexOf(list []string, want string) int {
	for i, s := range list {
		if s == want {
			return i
		}
	}
	return -1
}

func indexOfPrefix(list []string, prefix string) int {
	for i, s := range list {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

func TestShipRefusesUncommittedChangesToTrackedFiles(t *testing.T) {
	lane := shipLaneFor(t, "", LaneState{Ticket: "ENG-1"})
	f := newShipFake()
	f.dirty = " M web/app.ts\n M api/main.py"
	useShip(t, f, greenResult(), greenReport, "t")
	err := shipLane(&bytes.Buffer{}, lane, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "uncommitted") || !strings.Contains(err.Error(), "2 tracked files") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("%v", err)
	}
	if f.count("git push") != 0 || f.count("gh pr") != 1 && f.count("gh pr create") != 0 {
		t.Fatalf("a refusal pushes and opens nothing: %v", f.calls)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "git status --porcelain --untracked-files=no") {
		t.Fatalf("untracked files are not what is asked about: %v", f.calls)
	}

	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{"force": "true"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.body, "shipped with --force: ") || !strings.Contains(f.body, "uncommitted changes") {
		t.Fatalf("--force names it:\n%s", f.body)
	}
}
