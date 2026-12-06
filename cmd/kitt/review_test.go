package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetupRunsAgainWhenALockfileChanges(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "mobile")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(appDir, "bun.lock")
	if err := os.WriteFile(lock, []byte("one\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lane := Lane{Path: dir}
	app := App{Name: "mobile", Dir: "apps/mobile", Setup: []string{"bun install"}}
	entry := &LaneState{Setup: []string{"mobile"}, SetupHash: map[string]string{"mobile": lockHash(lane, app)}}

	if !setupDoneIn(entry, lane, app) {
		t.Fatal("set up against the lockfile it has: done")
	}
	// A checkout's line endings are not a change of what is installed.
	if err := os.WriteFile(lock, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !setupDoneIn(entry, lane, app) {
		t.Fatal("line endings alone made the setup stale")
	}
	if err := os.WriteFile(lock, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if setupDoneIn(entry, lane, app) {
		t.Fatal("a changed lockfile still counts as set up")
	}
	// Set up before kitt kept hashes: stale once, where there is a lockfile.
	if setupDoneIn(&LaneState{Setup: []string{"mobile"}}, lane, app) {
		t.Fatal("no hash kept, a lockfile there: not done")
	}
	if !setupDoneIn(&LaneState{Setup: []string{"api"}}, lane, App{Name: "api", Dir: "nothing-here"}) {
		t.Fatal("no hash kept, no lockfile anywhere: done")
	}
}

func TestLockHashFallsBackToTheRootLockfile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "apps", "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if lockHash(Lane{Path: dir}, App{Name: "web", Dir: "apps/web"}) == "" {
		t.Fatal("a workspace's one lockfile at the root is the app's")
	}
}

func TestAnAppRunOnlyWhenTouchedIsTheMainCheckoutsElsewhere(t *testing.T) {
	cfg := RepoConfig{Apps: []App{
		{Name: "mobile", Port: 8081, Dev: "expo"},
		{Name: "api", Port: 8000, Dev: "docker", Own: "touched"},
	}}
	mobile := cfg.Apps[0]
	lane := Lane{Path: t.TempDir(), Slot: 3, State: &LaneState{}}

	if got := cfg.expand("http://localhost:{port:api}", mobile, lane); got != "http://localhost:8000" {
		t.Fatalf("a lane that leaves the API alone talks to the main checkout's: %s", got)
	}
	if lane.wants(cfg.Apps[1]) {
		t.Fatal("such a lane does not start an API of its own")
	}

	made := Lane{Path: lane.Path, Slot: 3, State: &LaneState{Apps: []string{"mobile", "api"}}}
	if got := cfg.expand("http://localhost:{port:api}", mobile, made); got != "http://localhost:8030" {
		t.Fatalf("a lane made for the API talks to its own: %s", got)
	}

	main := Lane{Path: lane.Path, IsMain: true, Slot: 0}
	if !main.wants(cfg.Apps[1]) {
		t.Fatal("the main checkout runs it")
	}
}

func TestPhoneLineSaysWhetherThePhoneIsThere(t *testing.T) {
	if got := phoneLine(nil); got == "" {
		t.Fatal("no lane on the phone still says how to send one")
	}
	// A relay that is not running is said as such, whatever the state remembers.
	down := &DeviceState{Name: "review", PID: -1, Port: 1, Open: 2}
	if relayRunning(down) || down.connected() {
		t.Fatal("a relay with no process is not running, and the phone is not connected through it")
	}
}

// A PR gets a lane of its own on its branch, which a commit there pushes to;
// asked again it is that lane, and a lane already on the branch is the PR's.
func TestPRLaneIsALaneOnItsBranch(t *testing.T) {
	w := newLaneWorld(t)
	git(t, w.seed, "checkout", "-q", "-b", "fix/login")
	git(t, w.seed, "commit", "-q", "--allow-empty", "-m", "fix")
	git(t, w.seed, "push", "-q", "origin", "fix/login")
	repo := RepoRef{Name: "r", Path: w.repo}
	cfg := loadRepoConfig(w.repo, "")
	pr := reviewPR{Number: 7, Title: "Fix the login", URL: "https://x/pull/7", Branch: "fix/login", Base: "main"}

	lane, made, err := prLane(repo, cfg, pr)
	if err != nil || !made {
		t.Fatalf("made %v: %v", made, err)
	}
	if lane.Name != "login" || lane.Branch != "fix/login" || lane.State.Review != 7 || lane.State.ReviewLane {
		t.Fatalf("%+v %+v", lane, lane.State)
	}
	if got := w.out(lane.Path, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/fix/login" {
		t.Fatalf("it tracks the PR's branch: %q", got)
	}
	again, made, err := prLane(repo, cfg, pr)
	if err != nil || made || again.Path != lane.Path {
		t.Fatalf("asked again it is that lane: %v %v %s", made, err, again.Path)
	}
}

// A fork's PR is checked out detached and runs on the main checkout's kitt.toml.
func TestPRLaneOfAForkRunsOnTheMainConfig(t *testing.T) {
	w := newLaneWorld(t)
	git(t, w.seed, "commit", "-q", "--allow-empty", "-m", "from a fork")
	git(t, w.seed, "push", "-q", "origin", "HEAD:refs/pull/9/head")
	lane, made, err := prLane(RepoRef{Name: "r", Path: w.repo}, loadRepoConfig(w.repo, ""), reviewPR{Number: 9, Branch: "main", Fork: true})
	if err != nil || !made {
		t.Fatalf("%v %v", made, err)
	}
	if !lane.State.MainConfig || lane.Branch != "" {
		t.Fatalf("%+v %+v", lane, lane.State)
	}
}
