package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// stdout is os.Stdout as an io.Writer value.
type stdout struct{}

func (stdout) Write(p []byte) (int, error) { return os.Stdout.Write(p) }

// The seams of `kitt ship`: git and gh, the checks, and the lane's tree. Tests swap them.
var (
	shipExec = func(dir, name string, args ...string) (string, error) {
		return runTimeout(dir, 120*time.Second, name, args...)
	}
	shipCheck  = func(lane Lane) (CheckResult, string) { return check(lane, false, "", false) }
	shipTreeOf = treeOf
)

type shipPR struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	IsDraft bool   `json:"isDraft"`
}

func cmdShip(args []string) error {
	rest, opts := flags(args, "force", "ready", "dry-run")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	return shipLane(stdout{}, lane, opts)
}

func openPRs(lane Lane) ([]shipPR, error) {
	out, err := shipExec(lane.Path, "gh", "pr", "list", "--head", lane.Branch, "--state", "open", "--json", "number,url,isDraft")
	if err != nil {
		return nil, fail("the pull requests could not be read: %s", firstLine(out+" "+err.Error()))
	}
	var prs []shipPR
	if err := json.Unmarshal([]byte(orText(out, "[]")), &prs); err != nil {
		return nil, fail("the pull requests could not be read: %v", err)
	}
	return prs, nil
}

// shipBase is the branch the pull request targets: the one the lane was made on
// (kitt new --base), the lane a fork was branched from, else the repo's base.
func shipBase(lane Lane, cfg RepoConfig, given string) string {
	switch {
	case given != "":
		return strings.TrimPrefix(given, "origin/")
	case lane.State != nil && lane.State.Base != "":
		return lane.State.Base
	case lane.State != nil && lane.State.ForkBranch != "":
		return lane.State.ForkBranch
	}
	return cfg.Base
}

// shipLane checks a lane, pushes its branch once and opens a draft pull request. It
// never marks one ready: only opts["ready"] does, and only for a pull request that exists.
func shipLane(out io.Writer, lane Lane, opts map[string]string) error {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.ShipErr != nil {
		return cfg.ShipErr
	}
	if lane.IsMain || lane.Branch == "" {
		return fail("kitt ship is for a lane: the main checkout has no branch of its own to ship")
	}
	if opts["ready"] != "" {
		prs, err := openPRs(lane)
		if err != nil {
			return err
		}
		if len(prs) == 0 {
			return fail("no pull request for %s: run kitt ship first", lane.Branch)
		}
		if out, err := shipExec(lane.Path, "gh", "pr", "ready", fmt.Sprint(prs[0].Number)); err != nil {
			return fail("%s", firstLine(out+" "+err.Error()))
		}
		fmt.Fprintf(out, "marked ready: %s\n", prs[0].URL)
		return nil
	}

	st := LaneState{}
	if lane.State != nil {
		st = *lane.State
	}

	result, report := shipCheck(lane)
	fmt.Fprint(out, report)
	var reasons []string
	if n := len(result.Failed); n > 0 {
		reasons = append(reasons, fmt.Sprintf("%d of %d checks failed", n, result.Passed+n))
	}
	// What is not committed is not in the pull request.
	if dirty, _ := shipExec(lane.Path, "git", "status", "--porcelain", "--untracked-files=no"); strings.TrimSpace(dirty) != "" {
		n := len(strings.Split(strings.TrimSpace(dirty), "\n"))
		reasons = append(reasons, fmt.Sprintf("uncommitted changes to %d tracked file%s (they would not be in the pull request)", n, map[bool]string{true: "", false: "s"}[n == 1]))
	}
	head, _ := shipExec(lane.Path, "git", "rev-parse", "HEAD")
	if p := st.Proof; p != nil {
		switch {
		case p.Status == "running":
			reasons = append(reasons, "the proof is still running (kitt proof end)")
		case p.Status == "fail":
			reasons = append(reasons, "the proof failed"+orText(": "+p.Note, ""))
		case p.Tree != "" && shipTreeOf(lane.Path) != p.Tree, p.Tree == "" && p.Commit != head:
			reasons = append(reasons, "the proof is stale: the code changed since")
		}
	}
	if st.Proof != nil && st.Proof.Status != "running" {
		if place, err := findSheet("", ""); err == nil {
			if state, v := sheetPostState(place.Spec); state == "unposted" || state == "changed" {
				reasons = append(reasons, fmt.Sprintf("proof sheet v%d is not on the issue (kitt proof sheet post)", v))
			}
		}
	}
	forced := ""
	if len(reasons) > 0 {
		for _, r := range reasons {
			fmt.Fprintf(out, "✗ %s\n", r)
		}
		if opts["force"] == "" {
			return fail("not shipped: %s: fix it, or --force ships anyway and says so in the pull request", strings.Join(reasons, "; "))
		}
		forced = strings.Join(reasons, "; ")
	}

	title, body := shipText(lane, cfg, st, report, forced)
	base := shipBase(lane, cfg, opts["base"])
	if opts["dry-run"] != "" {
		fmt.Fprintf(out, "dry run: would push %s and open a draft pull request into %s\n\ntitle: %s\n\n%s\n", lane.Branch, base, title, body)
		return nil
	}

	prs, err := openPRs(lane)
	if err != nil {
		return err
	}
	if len(prs) > 0 {
		pushNeeded, err := shipAhead(lane, head)
		if err != nil {
			return err
		}
		if pushNeeded {
			if err := shipPush(out, lane); err != nil {
				return err
			}
		}
		state := "already open"
		if !pushNeeded {
			state = "already open, the branch has nothing new"
		}
		fmt.Fprintf(out, "pull request %s: %s (no second one opened; a person marks it ready)\n", state, prs[0].URL)
		return nil
	}

	if err := shipPush(out, lane); err != nil {
		return err
	}
	file, err := os.CreateTemp("", "kitt-ship-*.md")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(body); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	created, err := shipExec(lane.Path, "gh", "pr", "create", "--draft", "--base", base, "--head", lane.Branch, "--title", title, "--body-file", file.Name())
	if err != nil {
		return fail("the branch is pushed but the pull request was not opened: %s", firstLine(created+" "+err.Error()))
	}
	url := created
	if i := strings.LastIndex(strings.TrimSpace(created), "\n"); i >= 0 {
		url = created[i+1:]
	}
	fmt.Fprintf(out, "draft pull request into %s: %s\nIt stays a draft: a person marks it ready (kitt ship --ready).\n", base, strings.TrimSpace(url))
	return nil
}

func shipPush(out io.Writer, lane Lane) error {
	if o, err := shipExec(lane.Path, "git", "push", "-u", "origin", lane.Branch); err != nil {
		return fail("push failed: %s", firstLine(o+" "+err.Error()))
	}
	fmt.Fprintf(out, "pushed %s\n", lane.Branch)
	return nil
}

// shipAhead says whether the branch has commits origin's copy lacks; a branch whose
// origin copy is not behind it has diverged and is not pushed.
func shipAhead(lane Lane, head string) (bool, error) {
	o, err := shipExec(lane.Path, "git", "ls-remote", "origin", "refs/heads/"+lane.Branch)
	if err != nil {
		return false, fail("origin could not be asked: %s", firstLine(o+" "+err.Error()))
	}
	remote := strings.Fields(o)
	if len(remote) == 0 {
		return true, nil
	}
	if remote[0] == head {
		return false, nil
	}
	if _, err := shipExec(lane.Path, "git", "merge-base", "--is-ancestor", remote[0], "HEAD"); err != nil {
		return false, fail("%s has diverged from origin's copy: not pushed; rebase or merge it first", lane.Branch)
	}
	return true, nil
}

// shipText is the pull request's title and body from [ship] (or the defaults).
func shipText(lane Lane, cfg RepoConfig, st LaneState, report, forced string) (string, string) {
	ticket := st.Ticket
	if ticket == "" && st.Issue > 0 {
		ticket = fmt.Sprintf("#%d", st.Issue)
	}
	var checks []string
	for _, line := range strings.Split(report, "\n") {
		if strings.HasPrefix(line, "✓") || strings.HasPrefix(line, "✗") {
			checks = append(checks, "- "+line)
		}
	}
	checkText := orText(strings.Join(checks, "\n"), "no checks ran")

	proof := "no proof"
	if p := st.Proof; p != nil {
		proof = fmt.Sprintf("%s, %d shots, %s ago", p.Status, p.Shots, ago(p.Started))
		if p.Note != "" {
			proof += "\n" + p.Note
		}
	}

	subject := ""
	if cfg.Ship.Title == "" {
		subject, _ = shipExec(lane.Path, "git", "log", "-1", "--format=%s")
	}
	fill := strings.NewReplacer("{ticket}", ticket, "{title}", st.Title, "{url}", st.URL, "{branch}", lane.Branch, "{checks}", checkText, "{proof}", proof)

	title := strings.TrimSpace(subject)
	if cfg.Ship.Title != "" {
		title = fill.Replace(cfg.Ship.Title)
	}
	template := cfg.Ship.Body
	if template == "" {
		template = "## Checks\n\n{checks}\n\n## Proof\n\n{proof}\n"
		if ticket != "" {
			template = "Closes {ticket}\n\n" + template
		}
	}
	body := fill.Replace(template)
	if forced != "" {
		body += "\n\nshipped with --force: " + forced + "\n"
	}
	return title, body
}
