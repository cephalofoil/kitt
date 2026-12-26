package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// --- kitt pr, kitt review ----------------------------------------------------

// A pull request is worked on and looked at in a lane of its own, like any
// work: kitt pr checks it out as one (its branch, tracking origin's, so a
// commit there goes to the PR), kitt review does the same and starts its
// servers, runs its checks if asked and shows where a phone loads it. A PR
// whose branch has a lane already is that lane. A PR from a fork is checked
// out detached (its branch is not the repo's) and runs on the main
// checkout's kitt.toml: a fork's file is not trusted to run commands.

type reviewPR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Branch string `json:"headRefName"`
	Base   string `json:"baseRefName"`
	Fork   bool   `json:"isCrossRepository"`
	Closes []struct {
		Number int `json:"number"`
	} `json:"closingIssuesReferences"`
}

func cmdPr(args []string) error { return openPR(args, false) }

func cmdReview(args []string) error { return openPR(args, true) }

// openPR is kitt pr (review false) and kitt review (true).
func openPR(args []string, review bool) error {
	rest, opts := flags(args, "rebase", "check", "no-up", "no-phone", "focus", "no-setup")
	repo, err := findRepo(opts["repo"])
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(repo.Path, "")
	if len(rest) == 0 && review {
		return reviewList(repo)
	}
	if len(rest) == 0 || !isNumber(rest[0]) {
		if review {
			return fail("usage: kitt review [<pr>] [--rebase] [--check] [--no-up] [--no-phone] [--focus] [--host ip] [--repo r]")
		}
		return fail("usage: kitt pr <number> [--repo r] [--focus] [--no-setup]")
	}

	var pr reviewPR
	out, err := run(repo.Path, "gh", "pr", "view", rest[0], "--json", "number,title,url,state,headRefName,baseRefName,isCrossRepository,closingIssuesReferences")
	if err != nil {
		return fail("PR #%s: %v", rest[0], err)
	}
	_ = json.Unmarshal([]byte(out), &pr)
	if pr.State != "OPEN" {
		fmt.Printf("  note    PR #%d is %s\n", pr.Number, strings.ToLower(pr.State))
	}

	lane, made, err := prLane(repo, cfg, pr)
	if err != nil {
		return err
	}
	if made {
		fmt.Printf("lane %s  slot %d  PR #%d  %s\n  %s\n", lane.Name, lane.Slot, pr.Number, pr.Branch, lane.Path)
	} else {
		fmt.Printf("PR #%d is the lane %s\n", pr.Number, lane.Name)
	}

	if opts["rebase"] != "" {
		base := cmp.Or(pr.Base, cfg.Base)
		_, _ = runTimeout(lane.Path, 60*time.Second, "git", "fetch", "--quiet", "origin", base)
		if _, err := run(lane.Path, "git", "rebase", "--quiet", "origin/"+base); err != nil {
			_, _ = run(lane.Path, "git", "rebase", "--abort")
			fmt.Printf("  note    #%d does not rebase cleanly on %s: it is checked out as it is\n", pr.Number, base)
		} else {
			fmt.Printf("  rebased on origin/%s\n", base)
		}
	}

	cfg = loadRepoConfig(repo.Path, lane.Path)
	noteRules(lane)
	if made {
		if apps := lane.State.Apps; len(apps) > 0 {
			fmt.Printf("  apps    %s\n", strings.Join(apps, ", "))
		}
		linkFiles(lane, cfg, os.Stdout)
	}
	if opts["no-setup"] == "" {
		if made {
			setupLane(lane, cfg)
		} else {
			// A lane there already installs again only for a changed lockfile.
			for _, app := range cfg.Apps {
				if lane.wants(app) {
					if ok, _ := ensureSetupRan(lane, cfg, app); !ok {
						return fail("%s did not install in %s", app.Name, lane.Name)
					}
				}
			}
		}
	}

	up := review && opts["no-up"] == ""
	if up {
		lines, _, err := upApps(lane, nil, false, false, false)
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
	if hasHerdr() && (made || opts["focus"] != "") {
		if _, err := herdrOpen(lane, opts["focus"] != ""); err != nil {
			fmt.Printf("  herdr   %v\n", err)
		}
	}
	if up && opts["no-phone"] == "" && cfg.expo() != nil {
		return reviewPhone(lane, opts["host"])
	}
	return nil
}

// prLane is the lane of a pull request: the lane on its branch (or made for
// it), else one made now (made says which), about the apps the PR touches.
func prLane(repo RepoRef, cfg RepoConfig, pr reviewPR) (lane Lane, made bool, err error) {
	for _, l := range lanesOf(repo, loadState()) {
		onBranch := !pr.Fork && pr.Branch != "" && l.Branch == pr.Branch
		if !onBranch && (l.State == nil || l.State.Review != pr.Number || l.State.ReviewLane) {
			continue
		}
		if !l.Managed {
			return l, false, fail("#%d is checked out at %s, which is not a lane yet: kitt adopt %s", pr.Number, l.Path, l.Path)
		}
		if l.IsMain {
			return l, false, fail("#%d's branch %s is the main checkout's: switch it back to %s first", pr.Number, pr.Branch, cfg.Base)
		}
		_ = updateState(func(s *State) {
			e := s.laneEntry(l)
			e.Review, e.URL = pr.Number, cmp.Or(e.URL, pr.URL)
			e.Title = cmp.Or(e.Title, pr.Title)
		})
		l, _ = findLaneAt(repo, l.Path)
		return l, false, nil
	}

	name := ""
	if !pr.Fork {
		name = slug(pr.Branch[strings.LastIndex(pr.Branch, "/")+1:], 40)
	}
	if name == "" {
		name = fmt.Sprintf("pr-%d", pr.Number)
	}
	path := filepath.Join(cfg.lanesDir(repo.Path), name)
	if exists(path) {
		name = fmt.Sprintf("pr-%d", pr.Number)
		path = filepath.Join(cfg.lanesDir(repo.Path), name)
	}
	if exists(path) {
		return Lane{}, false, fail("%s exists already and is not #%d's lane", path, pr.Number)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Lane{}, false, err
	}
	entry := LaneState{Repo: repo.Name, Name: name, Path: path, Created: time.Now(), Title: pr.Title, URL: pr.URL, Review: pr.Number}
	if len(pr.Closes) > 0 {
		// The issue it closes is the lane's ticket.
		entry.Issue = pr.Closes[0].Number
	}

	branch := ""
	if !pr.Fork && pr.Branch != "" {
		fmt.Printf("fetching #%d  %s\n", pr.Number, pr.Branch)
		if _, err := runTimeout(repo.Path, 90*time.Second, "git", "fetch", "--quiet", "origin", pr.Branch+":refs/remotes/origin/"+pr.Branch); err != nil {
			return Lane{}, false, err
		}
		if _, err := run(repo.Path, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+pr.Branch); err == nil {
			if _, err := runTimeout(repo.Path, 90*time.Second, "git", "worktree", "add", path, pr.Branch); err != nil {
				return Lane{}, false, err
			}
			// A local copy of the branch may be older than the PR: bring it up, or say that it differs.
			if _, err := run(path, "git", "merge", "--ff-only", "origin/"+pr.Branch); err != nil {
				fmt.Printf("  note    the local %s differs from the PR and was left as it is\n", pr.Branch)
			}
		} else if _, err := runTimeout(repo.Path, 90*time.Second, "git", "worktree", "add", "--track", "-b", pr.Branch, path, "origin/"+pr.Branch); err != nil {
			return Lane{}, false, err
		}
		branch, entry.Branch = pr.Branch, pr.Branch
	} else {
		ref := fmt.Sprintf("refs/remotes/origin/pr/%d", pr.Number)
		fmt.Printf("fetching #%d  from a fork\n", pr.Number)
		if _, err := runTimeout(repo.Path, 90*time.Second, "git", "fetch", "--quiet", "--force", "origin", fmt.Sprintf("pull/%d/head:%s", pr.Number, ref)); err != nil {
			return Lane{}, false, err
		}
		if _, err := runTimeout(repo.Path, 90*time.Second, "git", "worktree", "add", "--detach", path, ref); err != nil {
			return Lane{}, false, err
		}
		entry.Branch, entry.MainConfig = pr.Branch, true
		fmt.Println("  note    a fork's PR: kitt cannot push to it, and runs it on the main checkout's kitt.toml")
	}
	if err := updateState(func(s *State) {
		entry.Slot = s.freeSlot(repo.Name)
		s.Lanes[norm(path)] = &entry
	}); err != nil {
		return Lane{}, false, err
	}
	lane = Lane{Repo: repo.Name, Main: repo.Path, Path: path, Name: name, Branch: branch, Slot: entry.Slot, Managed: true, State: &entry}

	// The lane is about what the PR touches.
	var apps []string
	for _, app := range touchedApps(lane, loadRepoConfig(repo.Path, path)) {
		if app.Dev != "" && !app.Shared {
			apps = append(apps, app.Name)
		}
	}
	if len(apps) > 0 {
		entry.Apps = apps
		_ = updateState(func(s *State) {
			if kept := s.Lanes[norm(path)]; kept != nil {
				kept.Apps = apps
			}
		})
	}
	return lane, true, nil
}

// reviewList names the repo's lanes made for pull requests.
func reviewList(repo RepoRef) error {
	n := 0
	for _, l := range lanesOf(repo, loadState()) {
		if l.State != nil && l.State.Review > 0 && !l.State.ReviewLane {
			fmt.Printf("#%-5d %-24s %s\n       %s\n", l.State.Review, l.Name, l.State.Title, l.Path)
			n++
		}
	}
	if n == 0 {
		fmt.Println("no pull request has a lane: kitt review <number> gives one its own")
	}
	return nil
}

// reviewPhone prints where a phone loads the PR's lane, with the code to scan.
func reviewPhone(lane Lane, host string) error {
	view, err := phone(lane, host, false, false)
	if err != nil {
		return err
	}
	fmt.Printf("\nphone → %s\n\n%s\n\n", view.URL, qr(view.Link))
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
