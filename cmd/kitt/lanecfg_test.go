package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// A lane whose kitt.toml has [tracker] while the main checkout's has none: the
// lane's own file is the one a command that runs for the lane reads.
var laneOnlyToml = "[tracker]\nkind = \"linear\"\nteam = \"ENG\"\n[[journey]]\nname = \"j\"\nrun = " + tomlLine() + "\n[ship]\ntitle = \"from the lane's file\"\n"

func inDir(t *testing.T, dir string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func laneWithItsOwnTracker(t *testing.T) (*laneWorld, Lane) {
	t.Helper()
	w := newLaneWorld(t)
	if err := w.new("a-slice"); err != nil {
		t.Fatal(err)
	}
	path := w.lanePath("a-slice")
	writeToml(t, path, laneOnlyToml)
	lane, err := findLane(path)
	if err != nil {
		t.Fatal(err)
	}
	return w, lane
}

func TestTrackerCommandInALaneReadsTheLanesConfig(t *testing.T) {
	t.Setenv("LINEAR_API_KEY", sentinelKey)
	w, lane := laneWithItsOwnTracker(t)

	inDir(t, lane.Path)
	text, err := trackerDescription("")
	if err != nil || !strings.Contains(text, "linear") || !strings.Contains(text, "ENG") {
		t.Fatalf("in the lane: %q %v", text, err)
	}
	if strings.Contains(text, sentinelKey) {
		t.Fatalf("the key was printed: %q", text)
	}

	inDir(t, w.repo)
	if text, err := trackerDescription(""); err != nil || !strings.Contains(text, "github") {
		t.Fatalf("in the main checkout: %q %v", text, err)
	}
	// --repo names the repo, not a lane: the main checkout's file.
	inDir(t, lane.Path)
	if text, err := trackerDescription("r"); err != nil || !strings.Contains(text, "github") {
		t.Fatalf("--repo: %q %v", text, err)
	}
}

func TestBacklogInALaneUsesTheLanesTracker(t *testing.T) {
	_, lane := laneWithItsOwnTracker(t)
	f := &fakeTracker{listed: []Issue{linearIssue()}}
	var kinds []string
	old := trackerFor
	trackerFor = func(cfg RepoConfig, dir string) (tracker, error) {
		kinds = append(kinds, cfg.Tracker.Kind)
		return f, nil
	}
	t.Cleanup(func() { trackerFor = old })

	inDir(t, lane.Path)
	issues, err := backlogIssues("")
	if err != nil || len(issues) != 1 || issues[0].Ticket != "ENG-5" || strings.Join(kinds, ",") != "linear" {
		t.Fatalf("%+v %v kinds %v", issues, err, kinds)
	}
}

func TestProveInALaneUsesTheLanesTrackerAndConfig(t *testing.T) {
	_, lane := laneWithItsOwnTracker(t)
	lane.Managed = true
	setTicket(t, lane, "ENG-5", 0)
	old, oldHas := proveScreenshot, proveHasDevice
	proveHasDevice = func(Lane, RepoConfig) bool { return false }
	t.Cleanup(func() { proveScreenshot, proveHasDevice = old, oldHas })
	f := &fakeTracker{}
	var kinds []string
	oldFor := trackerFor
	trackerFor = func(cfg RepoConfig, dir string) (tracker, error) {
		kinds = append(kinds, cfg.Tracker.Kind)
		return f, nil
	}
	t.Cleanup(func() { trackerFor = oldFor })

	if err := proveLane(&bytes.Buffer{}, lane, "j", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if len(f.notes) != 1 || strings.Join(kinds, ",") != "linear" {
		t.Fatalf("notes %v tracker kinds %v: the proof was posted through the main checkout's tracker", f.notes, kinds)
	}
}

func TestShipInALaneReadsTheLanesShipConfig(t *testing.T) {
	_, lane := laneWithItsOwnTracker(t)
	lane.Branch = "user/a-slice"
	lane.State = &LaneState{Ticket: "ENG-5"}
	f := newShipFake()
	useShip(t, f, greenResult(), greenReport, "t")
	if err := shipLane(&bytes.Buffer{}, lane, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if f.title != "from the lane's file" || !strings.Contains(f.body, "Closes ENG-5") {
		t.Fatalf("title %q body:\n%s", f.title, f.body)
	}
}
