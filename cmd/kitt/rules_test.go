package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRules(t *testing.T, w *laneWorld, text string) {
	t.Helper()
	writeToml(t, w.repo, "name = \"r\"\nbase = \"main\"\n[agent]\nrules = \"docs/rules.md\"\n")
	if text == "" {
		return
	}
	if err := os.MkdirAll(filepath.Join(w.repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.repo, "docs", "rules.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The three kinds of lane: for a GitHub issue, for a Linear ticket, for a pull request.
func TestEveryLaneGetsTheRules(t *testing.T) {
	w := newLaneWorld(t)
	writeRules(t, w, "Checks run in CI.\n")
	if err := w.new("one"); err != nil {
		t.Fatal(err)
	}
	made, err := findLane("one")
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadRepoConfig(made.Main, made.Path)
	for name, state := range map[string]LaneState{
		"issue":         {Issue: 12, Title: "Login"},
		"linear ticket": {Ticket: "ENG-5", Prompt: ticketPrompt(cfg, linearIssue())},
	} {
		lane := made
		lane.State = &state
		got := agentPrompt(lane, cfg, "")
		if !strings.HasSuffix(got, "\n\n"+rulesHint) || !strings.Contains(got, "kitt card post") {
			t.Errorf("%s: the rules come on top of kitt's prompt:\n%s", name, got)
		}
		if again := withRules(lane, got); again != got {
			t.Errorf("%s: the hint is there twice", name)
		}
		if typed := agentPrompt(lane, cfg, "make it blue"); typed != "make it blue" {
			t.Errorf("%s: a typed prompt stays as typed: %q", name, typed)
		}
	}

	// A pull request's lane starts a blank agent: the plugin asks kitt for the hint.
	git(t, w.seed, "checkout", "-q", "-b", "fix/login")
	git(t, w.seed, "commit", "-q", "--allow-empty", "-m", "fix")
	git(t, w.seed, "push", "-q", "origin", "fix/login")
	pr, _, err := prLane(RepoRef{Name: "r", Path: w.repo}, cfg, reviewPR{Number: 7, Title: "Fix", Branch: "fix/login", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if out := printed(t, func() error { return cmdRules([]string{pr.Name, "--hint"}) }); strings.TrimSpace(out) != rulesHint {
		t.Errorf("the hint for a pull request's lane: %q", out)
	}
	if out := printed(t, func() error { return cmdRules([]string{pr.Name}) }); strings.TrimSpace(out) != "Checks run in CI." {
		t.Errorf("the rules in a pull request's lane: %q", out)
	}

	// Changed in the one place, a lane at work reads the new text.
	writeRules(t, w, "Checks run here.\n")
	if out := printed(t, func() error { return cmdRules([]string{pr.Name}) }); strings.TrimSpace(out) != "Checks run here." {
		t.Errorf("after a change: %q", out)
	}
}

func TestRulesFileMissing(t *testing.T) {
	w := newLaneWorld(t)
	writeRules(t, w, "")
	if err := w.new("one"); err != nil {
		t.Fatal(err)
	}
	if err := cmdRules([]string{"one"}); err == nil || !strings.Contains(err.Error(), "docs/rules.md") {
		t.Errorf("kitt rules names the missing file: %v", err)
	}
	lane, err := findLane("one")
	if err != nil {
		t.Fatal(err)
	}
	if out := printed(t, func() error { noteRules(lane); return nil }); !strings.Contains(out, "docs/rules.md") {
		t.Errorf("starting an agent says it: %q", out)
	}
	if got := withRules(lane, "Go"); got != "Go" {
		t.Errorf("no hint to a file that is not there: %q", got)
	}
	issues := configIssues(loadRepoConfig(w.repo, ""))
	found := false
	for _, one := range issues {
		found = found || one.Key == "agent.rules" && one.Severity == "error"
	}
	if !found {
		t.Errorf("the settings do not name it: %+v", issues)
	}
}

func TestWithoutRulesNothingChanges(t *testing.T) {
	w := newLaneWorld(t)
	if err := w.new("one"); err != nil {
		t.Fatal(err)
	}
	lane, err := findLane("one")
	if err != nil {
		t.Fatal(err)
	}
	lane.State = &LaneState{Issue: 12, Title: "Login"}
	if got := agentPrompt(lane, RepoConfig{}, ""); strings.Contains(got, "kitt rules") {
		t.Errorf("a hint without rules:\n%s", got)
	}
	if out := printed(t, func() error { return cmdRules([]string{"one", "--hint"}) }); out != "" {
		t.Errorf("--hint without rules prints %q", out)
	}
}

// printed is what a command that has to succeed prints.
func printed(t *testing.T, run func() error) string {
	t.Helper()
	return captureStdout(t, func() {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	})
}
