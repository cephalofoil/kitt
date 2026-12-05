package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// --- kitt review -------------------------------------------------------------

// A lane per pull request is right for work on it, and slow for looking at it:
// every lane installs, builds its API and bundles its app from cold, and the
// phone's address changes with each. The review lane is one worktree per repo
// that stays: its servers keep running, a pull request is checked out into it,
// Metro picks the change up from its cache, and the phone's address is the same
// for every pull request.

const reviewName = "review"

// reviewLane is the repo's review lane, made the first time it is asked for.
func reviewLane(repo RepoRef, cfg RepoConfig) (Lane, error) {
	path := filepath.Join(cfg.lanesDir(repo.Path), reviewName)
	for _, lane := range lanesOf(repo, loadState()) {
		if norm(lane.Path) == norm(path) {
			if !lane.Managed {
				return lane, fail("%s is a worktree but not a lane: kitt adopt %s", path, path)
			}
			if lane.State != nil && !lane.State.ReviewLane {
				_ = updateState(func(s *State) { s.laneEntry(lane).ReviewLane = true })
			}
			return lane, nil
		}
	}
	if exists(path) {
		return Lane{}, fail("%s exists and is not a worktree of %s", path, repo.Name)
	}

	fmt.Printf("review lane: %s\n", path)
	_, _ = runTimeout(repo.Path, 60*time.Second, "git", "fetch", "--quiet", "origin", cfg.Base)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Lane{}, err
	}
	if _, err := runTimeout(repo.Path, 90*time.Second, "git", "worktree", "add", "--detach", path, "origin/"+cfg.Base); err != nil {
		return Lane{}, err
	}
	entry := LaneState{Repo: repo.Name, Name: reviewName, Path: path, Created: time.Now(), Title: "review lane", ReviewLane: true}
	if err := updateState(func(s *State) {
		entry.Slot = s.freeSlot(repo.Name)
		s.Lanes[norm(path)] = &entry
	}); err != nil {
		return Lane{}, err
	}
	lane := Lane{Repo: repo.Name, Main: repo.Path, Path: path, Name: reviewName, Slot: entry.Slot, Managed: true, State: &entry}
	linkFiles(lane, loadRepoConfig(repo.Path, path), os.Stdout)
	return lane, nil
}

type reviewPR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Branch string `json:"headRefName"`
	Base   string `json:"baseRefName"`
}

func cmdReview(args []string) error {
	rest, opts := flags(args, "rebase", "check", "no-up", "no-phone")
	repo, err := findRepo(opts["repo"])
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(repo.Path, "")
	lane, err := reviewLane(repo, cfg)
	if err != nil {
		return err
	}

	if len(rest) == 0 {
		return reviewStatus(lane, cfg, opts)
	}
	if !isNumber(rest[0]) {
		return fail("usage: kitt review [<pr>] [--rebase] [--check] [--no-up] [--no-phone] [--host ip] [--repo r]")
	}
	// Nothing on the review lane is anyone's work: a change there is lost on the next
	// pull request, so it is refused, not stashed out of sight.
	if out, _ := run(lane.Path, "git", "status", "--porcelain", "--untracked-files=no"); strings.TrimSpace(out) != "" {
		return fail("the review lane has changes: commit and push them to the PR first, or drop them (git -C %s checkout -- .)", lane.Path)
	}

	var pr reviewPR
	out, err := run(repo.Path, "gh", "pr", "view", rest[0], "--json", "number,title,url,state,headRefName,baseRefName")
	if err != nil {
		return fail("PR #%s: %v", rest[0], err)
	}
	_ = json.Unmarshal([]byte(out), &pr)
	if pr.State != "OPEN" {
		fmt.Printf("  note    PR #%d is %s\n", pr.Number, strings.ToLower(pr.State))
	}

	// pull/N/head is there for a branch of the repo and a fork's alike.
	ref := fmt.Sprintf("refs/remotes/origin/pr/%d", pr.Number)
	fmt.Printf("fetching #%d  %s\n", pr.Number, pr.Branch)
	if _, err := runTimeout(lane.Path, 90*time.Second, "git", "fetch", "--quiet", "--force", "origin", fmt.Sprintf("pull/%d/head:%s", pr.Number, ref)); err != nil {
		return err
	}
	base := pr.Base
	if base == "" {
		base = cfg.Base
	}
	_, _ = runTimeout(lane.Path, 60*time.Second, "git", "fetch", "--quiet", "origin", base)
	// Detached: the PR's branch may be checked out in its own lane, and git keeps a branch in one worktree.
	if _, err := run(lane.Path, "git", "checkout", "--quiet", "--detach", ref); err != nil {
		return err
	}
	if opts["rebase"] != "" {
		if _, err := run(lane.Path, "git", "rebase", "--quiet", "origin/"+base); err != nil {
			_, _ = run(lane.Path, "git", "rebase", "--abort")
			fmt.Printf("  note    #%d does not rebase cleanly on %s: it is checked out as it is\n", pr.Number, base)
		} else {
			fmt.Printf("  rebased on origin/%s\n", base)
		}
	}

	_ = updateState(func(s *State) {
		entry := s.laneEntry(lane)
		entry.Review, entry.Title, entry.URL, entry.Branch = pr.Number, fmt.Sprintf("#%d %s", pr.Number, pr.Title), pr.URL, pr.Branch
		entry.Checks, entry.Proof = nil, nil
	})
	lane, _ = findLaneAt(repo, lane.Path)
	fmt.Printf("review  #%d  %s\n  %s\n", pr.Number, pr.Title, pr.URL)

	touched := touchedApps(lane, cfg)
	var names []string
	for _, app := range touched {
		names = append(names, app.Name)
	}
	if len(names) > 0 {
		fmt.Printf("  apps    %s\n", strings.Join(names, ", "))
	}

	// Installs follow the lockfiles: only a PR that changes one installs.
	cfg = loadRepoConfig(repo.Path, lane.Path)
	var reinstalled []App
	for _, app := range cfg.Apps {
		if !lane.wants(app) && !contains(names, app.Name) {
			continue
		}
		ok, ran := ensureSetupRan(lane, cfg, app)
		if !ok {
			return fail("%s did not install in the review lane", app.Name)
		}
		if ran {
			reinstalled = append(reinstalled, app)
		}
	}

	if opts["no-up"] == "" {
		// A server running on what was installed before the install is stopped, to start again on the new.
		// So is one built from the code at its start (a container: it has a stop line) that the PR changes;
		// a dev server that reloads by itself (Metro, next dev) takes the checkout as it is.
		restart := reinstalled
		for _, app := range touched {
			if app.Stop != "" && !app.Shared {
				restart = append(restart, app)
			}
		}
		done := map[string]bool{}
		for _, app := range restart {
			if !done[app.Name] && listening(app.port(lane.Slot)) {
				stopDev(lane, cfg, app)
			}
			done[app.Name] = true
		}
		var start []string
		for _, app := range cfg.Apps {
			if app.Dev != "" && (lane.wants(app) || contains(names, app.Name)) {
				start = append(start, app.Name)
			}
		}
		lines, _, err := upApps(lane, start, false, false, false)
		for _, line := range lines {
			fmt.Println("  " + line)
		}
		if err != nil {
			return err
		}
	}

	if opts["check"] != "" {
		fmt.Println("checks")
		result, _ := check(lane, false, "", true)
		if len(result.Failed) > 0 {
			fmt.Printf("  %d of %d checks failed\n", len(result.Failed), result.Passed+len(result.Failed))
		}
	}

	if opts["no-phone"] == "" && cfg.expo() != nil && opts["no-up"] == "" {
		return reviewPhone(lane, opts["host"])
	}
	return nil
}

// reviewStatus says what the review lane has checked out and where a phone loads it.
func reviewStatus(lane Lane, cfg RepoConfig, opts map[string]string) error {
	if lane.State == nil || lane.State.Review == 0 {
		fmt.Printf("review lane %s: no pull request yet: kitt review <number>\n", lane.Path)
		return nil
	}
	fmt.Printf("review  %s\n  %s\n  %s\n", lane.State.Title, lane.State.URL, lane.Path)
	if result := lane.State.Checks; result != nil {
		fmt.Printf("  checks  %d passed, %d failed\n", result.Passed, len(result.Failed))
	}
	if cfg.expo() != nil && opts["no-phone"] == "" {
		view, err := phone(lane, opts["host"], true, false)
		if err != nil {
			return err
		}
		fmt.Printf("  phone   %s\n", view.URL)
		for _, note := range view.Notes {
			fmt.Println("  note    " + note)
		}
	}
	return nil
}

// reviewPhone prints where a phone loads the review lane, with the code to scan.
func reviewPhone(lane Lane, host string) error {
	view, err := phone(lane, host, false, false)
	if err != nil {
		return err
	}
	fmt.Printf("\nphone → %s\n\n%s\n\n", view.URL, qr(view.Link))
	fmt.Println("  The same address for every pull request: the dev client lists it under its recent ones.")
	for _, note := range view.Notes {
		fmt.Println("  note    " + note)
	}
	return nil
}

// stopDev stops one app of a lane: its pane closed, its stop line run, its port freed.
func stopDev(lane Lane, cfg RepoConfig, app App) {
	if entry := loadState().Lanes[lane.key()]; entry != nil {
		if last, ok := entry.Dev[app.Name]; ok && last.Pane != "" && hasHerdr() {
			_ = herdrNow().closePane(last.Pane)
		}
	}
	for _, line := range stopApps(lane, cfg, []App{app}, false) {
		fmt.Println("  " + line)
	}
	for _, line := range freePort(app.Name, app.port(lane.Slot)) {
		fmt.Println("  " + line)
	}
	fmt.Printf("  %-8s restarting on the PR's code\n", app.Name)
}

// findLaneAt is the lane of a repo at a path, as kitt knows it now.
func findLaneAt(repo RepoRef, path string) (Lane, error) {
	for _, lane := range lanesOf(repo, loadState()) {
		if norm(lane.Path) == norm(path) {
			return lane, nil
		}
	}
	return Lane{}, fail("no lane at %s", path)
}
