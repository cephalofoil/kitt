package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PR is the pull request of a lane's branch, as far as a dashboard row needs it.
type PR struct {
	Number int
	Title  string
	State  string
	Head   string
	Draft  bool
	// Checks is pass, fail, running, or empty when the PR reports none.
	Checks string
	Branch string
	// Base is the branch it goes to: another pull request's when it is built on that.
	Base   string
	Author string
	Bot    bool
	Cross  bool
	// Review is GitHub's review decision: APPROVED, CHANGES_REQUESTED,
	// REVIEW_REQUIRED, or "" when the repo asks for none.
	Review string
	// Conflicts is set when the PR does not merge cleanly.
	Conflicts bool
	// Reviewers are the people (and teams) asked to review it.
	Reviewers []string
	// Repo is the GitHub repo (owner/name): set on PRs read across repos (your
	// pull requests).
	Repo string
	// URL is the PR's page on GitHub.
	URL string
	// Closes are the issues it closes when merged, as GitHub has them.
	Closes []issueRef `json:"-"`
	// Closed is when it was merged or closed, zero while it is open.
	Closed time.Time `json:"-"`
}

// LaneView is a lane with everything read live: its work tree, its agent, its
// PR, which of its apps answer.
type LaneView struct {
	Lane
	Dirty     int
	Ahead     int
	Behind    int
	Agent     string
	AgentPane string
	Workspace string
	PR        *PR
	// Tree is the content id of the checkout, read only for lanes with a proof or checks to compare it to.
	Tree       string
	Up         []string
	Down       []string
	InEmulator bool
	// OnPhone says the phone on the Wi-Fi is sent this lane (kitt phone use).
	OnPhone bool
	// Lease is the repo's stack lease when this lane holds it (the single mode).
	Lease *Lease
	// Touched are the apps the lane changed files of, against its base branch.
	Touched []string
	// Install is "" when the lane's apps are installed, else "installing" or "missing".
	Install string
	// Shared are the apps every lane shares (one stack): their being up says
	// nothing about this lane.
	Shared []string
	// Linked is the ticket the repo's tracker has for the lane's pull request or
	// branch: nil when it was not asked or did not answer, without an ID when there is none.
	Linked *linkedTicket
}

type prCache struct {
	at   time.Time
	prs  map[string]*PR
	open []*PR
}

var (
	prMu    sync.Mutex
	prByDir = map[string]prCache{}
)

// prsOf reads a repo's pull requests, keyed by head branch, and keeps them for
// a while: the dashboard asks every few seconds. Open ones are read in full,
// closed and merged ones only the newest: lanePRs finds a lane's older one.
func prsOf(repoPath string, maxAge time.Duration) map[string]*PR {
	prs, _ := prData(repoPath, maxAge)
	return prs
}

// openPRsOf lists a repo's open pull requests a person opened, newest first.
// A bot's (Renovate's) are left out: they are not work to pick up here.
func openPRsOf(repoPath string, maxAge time.Duration) []*PR {
	_, open := prData(repoPath, maxAge)
	return open
}

const prFields = "number,url,title,state,isDraft,headRefName,baseRefName,headRefOid,statusCheckRollup,author,isCrossRepository,reviewDecision,mergeable,reviewRequests,closingIssuesReferences,closedAt"

// listPRs reads pull requests with `gh pr list`, newest first.
func listPRs(repoPath string, args ...string) ([]*PR, error) {
	out, err := runTimeout(repoPath, 25*time.Second, "gh", append([]string{"pr", "list", "--json", prFields}, args...)...)
	if err != nil {
		return nil, err
	}
	var list []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		Title  string `json:"title"`
		State  string `json:"state"`
		Draft  bool   `json:"isDraft"`
		Branch string `json:"headRefName"`
		Base   string `json:"baseRefName"`
		Head   string `json:"headRefOid"`
		Cross  bool   `json:"isCrossRepository"`
		Review string `json:"reviewDecision"`
		Merge  string `json:"mergeable"`
		Asked  []struct {
			Login string `json:"login"`
			Name  string `json:"name"`
			Slug  string `json:"slug"`
		} `json:"reviewRequests"`
		Closes []issueRef `json:"closingIssuesReferences"`
		Closed time.Time  `json:"closedAt"`
		Author struct {
			Login string `json:"login"`
			IsBot bool   `json:"is_bot"`
		} `json:"author"`
		Rollup []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			State      string `json:"state"`
		} `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	var prs []*PR
	for _, it := range list {
		pr := &PR{Number: it.Number, URL: it.URL, Title: it.Title, State: it.State, Head: it.Head, Draft: it.Draft,
			Branch: it.Branch, Base: it.Base, Author: it.Author.Login, Bot: it.Author.IsBot, Cross: it.Cross,
			Review: it.Review, Conflicts: it.Merge == "CONFLICTING", Closes: it.Closes, Closed: it.Closed}
		for _, who := range it.Asked {
			if name := cmp.Or(who.Login, who.Slug, who.Name); name != "" {
				pr.Reviewers = append(pr.Reviewers, name)
			}
		}
		for _, check := range it.Rollup {
			switch {
			case check.Conclusion == "FAILURE" || check.Conclusion == "TIMED_OUT" || check.Conclusion == "CANCELLED" || check.State == "FAILURE" || check.State == "ERROR":
				pr.Checks = "fail"
			case check.Status != "" && check.Status != "COMPLETED" || check.State == "PENDING":
				if pr.Checks != "fail" {
					pr.Checks = "running"
				}
			default:
				if pr.Checks == "" {
					pr.Checks = "pass"
				}
			}
		}
		prs = append(prs, pr)
	}
	return prs, nil
}

func prData(repoPath string, maxAge time.Duration) (map[string]*PR, []*PR) {
	prMu.Lock()
	defer prMu.Unlock()

	if cached, ok := prByDir[repoPath]; ok && time.Since(cached.at) < maxAge {
		return cached.prs, cached.open
	}

	opened, err := listPRs(repoPath, "--state", "open", "--limit", "100")
	if err != nil {
		if cached, ok := prByDir[repoPath]; ok {
			return cached.prs, cached.open
		}
		return map[string]*PR{}, nil
	}
	recent, _ := listPRs(repoPath, "--state", "all", "--limit", "40")

	prs := map[string]*PR{}
	var open []*PR
	for _, pr := range append(opened, recent...) {
		// gh lists newest first, and the open ones come first: the first PR seen
		// for a branch is its current one.
		if _, seen := prs[pr.Branch]; seen {
			continue
		}
		prs[pr.Branch] = pr
		if pr.State == "OPEN" && !pr.Bot {
			open = append(open, pr)
		}
	}

	prByDir[repoPath] = prCache{at: time.Now(), prs: prs, open: open}
	return prs, open
}

// lanePRs are the lanes' pull requests by branch, however old. The lists prsOf
// reads end somewhere: a lane whose branch is in neither is asked for by name.
func lanePRs(repoPath string, lanes []Lane, maxAge time.Duration) map[string]*PR {
	prs := prsOf(repoPath, maxAge)
	// None at all: gh did not answer, or there is nothing to find.
	if len(prs) == 0 {
		return prs
	}
	out := maps.Clone(prs)
	var mu sync.Mutex
	var wg sync.WaitGroup
	busy := make(chan struct{}, 4)
	for _, lane := range lanes {
		if lane.IsMain || !lane.Managed || lane.Branch == "" || prs[lane.Branch] != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			busy <- struct{}{}
			defer func() { <-busy }()
			if pr := prOfBranch(repoPath, lane.Branch, maxAge); pr != nil && ofLane(pr, lane) {
				mu.Lock()
				out[lane.Branch] = pr
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

// ofLane says whether a pull request found by its branch's name is the lane's:
// one that ended before the lane was made had another branch of that name.
func ofLane(pr *PR, lane Lane) bool {
	return pr.State == "OPEN" || lane.State == nil || lane.State.Review == pr.Number || pr.Head == lane.Head ||
		pr.Closed.After(lane.State.Created)
}

type branchAnswer struct {
	at time.Time
	// pr is nil when the branch has none; failed when gh did not say.
	pr     *PR
	failed bool
}

// keep is how long an answer stands. A pull request that ended stays ended (a
// reopened one is in the list of open ones), and a new one is in the list of the newest.
func (a branchAnswer) keep() time.Duration {
	switch {
	case a.failed, a.pr != nil && a.pr.State == "OPEN":
		return time.Minute
	case a.pr == nil:
		return 10 * time.Minute
	}
	return 24 * time.Hour
}

var (
	branchMu   sync.Mutex
	prByBranch = map[string]branchAnswer{}
)

// prOfBranch asks GitHub for a branch's pull request, the open one before the
// newest, and keeps the answer; maxAge 0 asks again.
func prOfBranch(repoPath, branch string, maxAge time.Duration) *PR {
	key := repoPath + "\x00" + branch
	branchMu.Lock()
	last, ok := prByBranch[key]
	branchMu.Unlock()
	if ok && maxAge > 0 && time.Since(last.at) < last.keep() {
		return last.pr
	}
	found, err := listPRs(repoPath, "--state", "all", "--head", branch, "--limit", "5")
	answer := branchAnswer{at: time.Now(), failed: err != nil}
	if err != nil {
		answer.pr = last.pr
	}
	for _, pr := range found {
		if answer.pr == nil || answer.pr.State != "OPEN" && pr.State == "OPEN" {
			answer.pr = pr
		}
	}
	branchMu.Lock()
	prByBranch[key] = answer
	branchMu.Unlock()
	return answer.pr
}

// forgetPRs makes the next read ask GitHub again.
func forgetPRs() {
	prMu.Lock()
	prByDir = map[string]prCache{}
	prMu.Unlock()
	branchMu.Lock()
	prByBranch = map[string]branchAnswer{}
	branchMu.Unlock()
}

func prOf(lane Lane) *PR {
	return lanePRs(lane.Main, []Lane{lane}, time.Minute)[lane.Branch]
}

// agentRank orders herdr's agent states by how much they want the person.
var agentRank = map[string]int{"blocked": 5, "done": 4, "working": 3, "idle": 2, "unknown": 1}

// views reads every lane of every registered repo. `withPRs` false skips GitHub.
func views(withPRs bool) []LaneView {
	state := loadState()
	agents := herdrAgents()
	installing := setupHolder()
	var out []LaneView

	for _, repo := range loadGlobal().Repos {
		lanes := lanesOf(repo, state)
		cfg := loadRepoConfig(repo.Path, "")
		lease, leased := readLease(repo.Name)
		leased = leased && cfg.Stack.single()
		open := herdrWorkspaceOf(repo.Path)
		if hasHerdr() {
			noteOpen(openChanges(lanes, open, repo.Path))
			if main := orphaned(lanes, open); main != nil {
				if ws, err := herdrOpen(*main, false); err == nil {
					open[main.key()] = ws
				}
			}
		}
		var prs map[string]*PR
		if withPRs {
			prs = lanePRs(repo.Path, lanes, 45*time.Second)
		}

		rows := make([]LaneView, len(lanes))
		var wg sync.WaitGroup
		for i, lane := range lanes {
			rows[i] = LaneView{Lane: lane, Workspace: open[lane.key()]}
			if !lane.Managed {
				continue
			}
			wg.Add(1)
			go func(view *LaneView) {
				defer wg.Done()
				if status, err := run(view.Path, "git", "status", "--porcelain"); err == nil && status != "" {
					view.Dirty = len(strings.Split(status, "\n"))
				}
				if counts, err := run(view.Path, "git", "rev-list", "--left-right", "--count", "HEAD...origin/"+cfg.Base); err == nil {
					fields := strings.Fields(counts)
					if len(fields) == 2 {
						view.Ahead, _ = strconv.Atoi(fields[0])
						view.Behind, _ = strconv.Atoi(fields[1])
					}
				}
				if view.State != nil && (view.State.Proof != nil || view.State.Checks != nil) {
					view.Tree = treeOf(view.Path)
				}
				if !view.IsMain {
					for _, app := range touchedApps(view.Lane, cfg) {
						view.Touched = append(view.Touched, app.Name)
					}
				}
				for _, app := range cfg.Apps {
					if app.Port == 0 || app.Dev == "" {
						continue
					}
					if app.Shared {
						view.Shared = append(view.Shared, app.Name)
					}
					if listening(app.port(view.Slot)) {
						view.Up = append(view.Up, app.Name)
					} else {
						view.Down = append(view.Down, app.Name)
					}
				}
			}(&rows[i])
		}
		wg.Wait()

		for i := range rows {
			view := &rows[i]
			// An agent belongs to the lane whose path is the longest prefix of its cwd.
			for _, agent := range agents {
				if !within(agent.Cwd, view.Path) || ownedByDeeper(agent.Cwd, view.Path, lanes) {
					continue
				}
				if agentRank[agent.Status] > agentRank[view.Agent] {
					view.Agent, view.AgentPane = agent.Status, agent.PaneID
				}
			}
			if view.Branch != "" && view.Branch != cfg.Base {
				view.PR = prs[view.Branch]
			}
			// The review lane holds its PR detached: the branch it noted finds it.
			if st := view.State; view.PR == nil && st != nil && st.Review > 0 && st.Branch != "" {
				if pr := prs[st.Branch]; pr != nil && pr.Number == st.Review {
					view.PR = pr
				}
			}
			view.InEmulator = state.Emulator != nil && state.Emulator.Lane == view.key()
			view.OnPhone = state.Device != nil && state.Device.Lane == view.key()
			if leased && lease.Lane == view.key() {
				held := lease
				view.Lease = &held
			}
			if len(missingSetup(view.Lane, cfg)) > 0 {
				view.Install = "missing"
				if installing == view.key() {
					view.Install = "installing"
				}
			}
		}
		out = append(out, rows...)
	}

	return out
}

func ownedByDeeper(cwd, path string, lanes []Lane) bool {
	for _, other := range lanes {
		if len(other.Path) > len(path) && within(cwd, other.Path) {
			return true
		}
	}
	return false
}

// --- kitt ls / env -----------------------------------------------------------

func cmdLs(args []string) error {
	_, opts := flags(args, "json", "all")
	rows := views(true)

	if opts["json"] != "" {
		type server struct {
			App    string `json:"app"`
			Port   int    `json:"port"`
			Up     bool   `json:"up"`
			Shared bool   `json:"shared"`
		}
		type row struct {
			Repo, Name, Path, Branch, Agent string
			Slot, Dirty, Ahead, Behind      int
			Managed, InEmulator, OnPhone    bool
			// Issue and Ticket say what the lane is for: a GitHub issue, a tracker's ENG-123.
			Issue  int    `json:",omitempty"`
			Ticket string `json:",omitempty"`
			PR     *PR
			Checks *CheckResult
			Proof  *ProofState
			Lease  *Lease
			// Space is the lane's workspace in the herdr kitt uses (the app's space id), or "".
			Space   string
			Servers []server
			// What the dashboard shows of a lane: its title, the apps it touched, its install state.
			Title string
			// AgentKind is what the lane's agent starts as (claude, opencode).
			AgentKind string
			// Blocked is another lane's hard lease that keeps this one off the stack: only --force gets past it.
			Blocked *Lease `json:",omitempty"`
			Touched []string
			IsMain  bool
			Install string
			// Hosted is set while apps of the lane run against a database that is not local.
			Hosted *HostedState `json:",omitempty"`
		}
		configs := map[string]RepoConfig{}
		var list []row
		for _, v := range rows {
			item := row{Repo: v.Repo, Name: v.Name, Path: v.Path, Branch: v.Branch, Agent: v.Agent, Slot: v.Slot,
				Dirty: v.Dirty, Ahead: v.Ahead, Behind: v.Behind, Managed: v.Managed, InEmulator: v.InEmulator, OnPhone: v.OnPhone, PR: v.PR, Lease: v.Lease,
				Space: v.Workspace, Servers: []server{}, Touched: v.Touched, IsMain: v.IsMain, Install: v.Install}
			if item.Touched == nil {
				item.Touched = []string{}
			}
			if v.State != nil {
				item.Checks, item.Proof = v.State.Checks, v.State.Proof
				item.Issue, item.Ticket, item.Title = v.State.Issue, v.State.Ticket, v.State.Title
				item.Hosted = v.State.Hosted
			}
			if item.Title == "" && v.PR != nil {
				item.Title = v.PR.Title
			}
			cfg, ok := configs[v.Main]
			if !ok {
				cfg = loadRepoConfig(v.Main, "")
				configs[v.Main] = cfg
			}
			item.AgentKind = laneAgentKind(v.Lane, cfg, "")
			if v.Managed {
				item.Blocked = blockingLease(v.Repo, v.key())
			}
			if v.Managed {
				up := map[string]bool{}
				for _, name := range v.Up {
					up[name] = true
				}
				for _, app := range cfg.Apps {
					if app.Port > 0 && app.Dev != "" {
						item.Servers = append(item.Servers, server{App: app.Name, Port: app.port(v.Slot), Up: up[app.Name], Shared: app.Shared})
					}
				}
			}
			list = append(list, item)
		}
		return json.NewEncoder(os.Stdout).Encode(list)
	}

	emu := currentEmulatorLock()
	for _, stack := range stacks() {
		if stack.Mode == "single" {
			fmt.Println("stack " + whoLine(stack, emu))
		}
	}
	unmanaged := 0
	for _, v := range rows {
		if !v.Managed && opts["all"] == "" {
			unmanaged++
			continue
		}
		fmt.Println(plainRow(v))
	}
	if unmanaged > 0 {
		fmt.Printf("+ %d other worktrees (kitt ls --all; kitt adopt <name> makes one a lane)\n", unmanaged)
	}
	return nil
}

func plainRow(v LaneView) string {
	parts := []string{fmt.Sprintf("%-28s", v.Repo+"/"+v.Name)}
	if v.Agent != "" {
		parts = append(parts, fmt.Sprintf("%-8s", v.Agent))
	} else {
		parts = append(parts, fmt.Sprintf("%-8s", "-"))
	}
	git := ""
	if v.Dirty > 0 {
		git += fmt.Sprintf("±%d ", v.Dirty)
	}
	if v.Behind > 0 {
		git += fmt.Sprintf("↓%d ", v.Behind)
	}
	parts = append(parts, fmt.Sprintf("%-9s", git))
	parts = append(parts, fmt.Sprintf("%-14s", prText(v)))
	parts = append(parts, fmt.Sprintf("%-10s", proofText(v)))
	if v.InEmulator {
		parts = append(parts, "emulator")
	}
	if v.OnPhone {
		parts = append(parts, "phone")
	}
	if v.Lease != nil {
		parts = append(parts, "stack:"+v.Lease.Kind)
	}
	return strings.TrimRight(strings.Join(parts, " "), " ")
}

func prText(v LaneView) string {
	if v.PR == nil {
		return "-"
	}
	mark := map[string]string{"pass": "✓", "fail": "✗", "running": "●", "": ""}[v.PR.Checks]
	switch v.PR.State {
	case "MERGED":
		return fmt.Sprintf("#%d merged", v.PR.Number)
	case "CLOSED":
		return fmt.Sprintf("#%d closed", v.PR.Number)
	}
	if v.PR.Draft {
		mark = strings.TrimSpace("draft " + mark)
	}
	return strings.TrimSpace(fmt.Sprintf("#%d %s", v.PR.Number, mark))
}

func proofText(v LaneView) string {
	if v.State == nil || v.State.Proof == nil {
		return "-"
	}
	proof := v.State.Proof
	switch proof.Status {
	case "running":
		return "proof …"
	case "pass":
		if proof.Tree != v.Tree {
			return "proof stale"
		}
		return "proof ✓"
	case "fail":
		return "proof ✗"
	}
	return "-"
}

// cmdEnv prints what a lane's processes should know: its ports, by app. An
// agent reads this instead of guessing 8081.
func cmdEnv(args []string) error {
	rest, _ := flags(args)
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	if !lane.Managed {
		return fail("%s is not a lane yet: kitt adopt %s", lane.Name, lane.Name)
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	fmt.Printf("KITT_LANE=%s\nKITT_SLOT=%d\nKITT_ROOT=%s\n", lane.Name, lane.Slot, lane.Path)
	for _, app := range cfg.Apps {
		if app.Port > 0 {
			fmt.Printf("KITT_PORT_%s=%d\n", strings.ToUpper(strings.ReplaceAll(app.Name, "-", "_")), app.port(lane.Slot))
		}
	}
	return nil
}
