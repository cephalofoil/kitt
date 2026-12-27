package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The ticket of one lane, for what runs beside its agent (`kitt status --json`,
// `kitt issue`) and `kitt ticket`, which gives a lane one. These are processes
// of their own and asked often, so the tracker's answer is kept on disk.

// laneAnswer is what the tracker last said of a lane's ticket.
type laneAnswer struct {
	Key    string        `json:"key"`
	Until  time.Time     `json:"until"`
	Ticket *linkedTicket `json:"ticket"`
}

// laneAskLimit is how long a caller waits for the tracker before it gets what
// was known.
const laneAskLimit = 8 * time.Second

func laneAnswersDir() string { return filepath.Join(configDir(), "tickets") }

// branchPR is a branch's pull request, nil without one; an error when GitHub did not say.
func branchPR(dir, branch string) (*PR, error) {
	out, err := runTimeout(dir, laneAskLimit, "gh", "pr", "view", branch, "--json", "number,url,title,state,isDraft,headRefName,closingIssuesReferences")
	if err != nil {
		if strings.Contains(err.Error(), "no pull requests found") {
			return nil, nil
		}
		return nil, err
	}
	var it struct {
		Number int        `json:"number"`
		URL    string     `json:"url"`
		Title  string     `json:"title"`
		State  string     `json:"state"`
		Draft  bool       `json:"isDraft"`
		Branch string     `json:"headRefName"`
		Closes []issueRef `json:"closingIssuesReferences"`
	}
	if err := json.Unmarshal([]byte(out), &it); err != nil {
		return nil, err
	}
	return &PR{Number: it.Number, URL: it.URL, Title: it.Title, State: it.State, Draft: it.Draft, Branch: it.Branch, Closes: it.Closes}, nil
}

// laneLinked is the lane's ticket as its tracker has it: its own, else the one
// of its pull request or branch. nil when the tracker did not answer.
func laneLinked(lane Lane, cfg RepoConfig) *linkedTicket {
	own := ownTicket(lane.State)
	if own == nil && (lane.Branch == "" || lane.Branch == cfg.Base) {
		return nil
	}
	id := ""
	if own != nil {
		id = own.ID
	}
	key := strings.Join([]string{lane.key(), lane.Branch, id, cfg.Tracker.linearTeam()}, "\n")
	file := filepath.Join(laneAnswersDir(), fmt.Sprintf("%x", sha256.Sum256([]byte(lane.key())))[:24]+".json")
	var last laneAnswer
	if data, err := os.ReadFile(file); err != nil || json.Unmarshal(data, &last) != nil || last.Key != key {
		last = laneAnswer{Key: key}
	}
	if time.Now().Before(last.Until) {
		return last.Ticket
	}

	asked := make(chan *linkedTicket, 1)
	go func() { asked <- askLane(lane, cfg, own) }()
	var got *linkedTicket
	select {
	case got = <-asked:
	case <-time.After(laneAskLimit):
	}
	// "None" may change any moment (a pull request just opened): it is asked again sooner.
	last.Until = time.Now().Add(linkedRetry)
	if got.known() {
		last.Until = time.Now().Add(linkedMaxAge)
	}
	if got != nil {
		last.Ticket = got
	}
	if data, err := json.Marshal(last); err == nil {
		_ = writeAtomic(file, data)
	}
	return last.Ticket
}

func askLane(lane Lane, cfg RepoConfig, own *laneTicket) *linkedTicket {
	repos := map[string]linkRepo{lane.Repo: {team: cfg.Tracker.linearTeam(), path: lane.Main}}
	row := LaneView{Lane: lane}
	row.Managed = true
	if own == nil {
		pr, err := branchPR(lane.Main, lane.Branch)
		if err != nil {
			return nil
		}
		row.PR = pr
		if pr == nil && ticketInBranch(lane.Branch, cfg.Tracker.linearTeam()) == "" {
			return &linkedTicket{}
		}
		fillLinked(repos, []*LaneView{&row}, nil, nil)
		return row.Linked
	}
	if own.On == "linear" {
		named, _ := linearTicketsNamed([]string{own.ID})
		if t, ok := named[own.ID]; ok {
			return &t
		}
		return nil
	}
	if is, ok := githubIssueStates(lane.Main, []int{lane.State.Issue}, linkedMaxAge)[lane.State.Issue]; ok {
		if own.URL == "" {
			own.URL = is.URL
		}
		return &linkedTicket{ID: own.ID, On: "github", Title: is.Title, URL: own.URL, State: githubTicketState(is, row)}
	}
	return nil
}

// --- kitt ticket ---------------------------------------------------------------------

// prLinker is a tracker that keeps the link between a ticket and a pull request itself.
type prLinker interface {
	linkPR(id, url string, closes bool) error
}

// linkPR links a pull request to a ticket. Without closes Linear leaves the
// ticket open when the pull request merges.
func (l *linearTracker) linkPR(id, url string, closes bool) error {
	n, err := l.node(id)
	if err != nil {
		return err
	}
	kind := "contributes"
	if closes {
		kind = "closes"
	}
	var out struct {
		Link struct {
			Success bool `json:"success"`
		} `json:"attachmentLinkGitHubPR"`
	}
	if err := l.do(`mutation($issue: String!, $url: String!, $kind: GitLinkKind) { attachmentLinkGitHubPR(issueId: $issue, url: $url, linkKind: $kind) { success } }`,
		map[string]any{"issue": n.ID, "url": url, "kind": kind}, &out); err != nil {
		return err
	}
	if !out.Link.Success {
		return fail("Linear did not link the pull request to %s", id)
	}
	return nil
}

const ticketUsage = "usage: kitt ticket [<issue> [lane]] [--closes] | kitt ticket <issue> --pr <n> [--repo r] [--closes]"

// cmdTicket: `kitt ticket` says the lane's ticket, `kitt ticket <issue>` gives the
// lane that one and links its pull request to it.
func cmdTicket(args []string) error {
	rest, opts := flags(args, "closes")
	if len(rest) > 2 {
		return fail(ticketUsage)
	}
	if opts["pr"] != "" {
		if len(rest) != 1 {
			return fail(ticketUsage)
		}
		return ticketOfPR(rest[0], opts)
	}
	name := opts["lane"]
	if len(rest) == 2 {
		name = rest[1]
	}
	lane, err := findLane(name)
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.TrackerErr != nil {
		return cfg.TrackerErr
	}
	if len(rest) == 0 {
		row := LaneView{Lane: lane, Linked: laneLinked(lane, cfg)}
		t := shownTicket(row, cfg.Tracker.linearTeam())
		if t == nil {
			return fail("%s has no ticket: kitt ticket <issue> gives it one", lane.Name)
		}
		fmt.Println(cmp.Or(strings.Join(linkedLine(row.Linked), ""), t.ID))
		return nil
	}

	if !lane.Managed || lane.State == nil || lane.IsMain {
		return fail("%s is no lane: only a lane has a ticket", lane.Name)
	}
	issue, tr, err := issueNamed(rest[0], cfg, lane.Path)
	if err != nil {
		return err
	}
	if err := updateState(func(s *State) {
		if e := s.Lanes[lane.key()]; e != nil {
			e.Ticket, e.Issue, e.Title, e.URL = issue.Ticket, 0, issue.Title, issue.URL
			if issue.Ticket == "" {
				e.Issue = issue.Number
			}
		}
	}); err != nil {
		return err
	}
	ticketsChanged()
	said := lane.Name + " is for " + issue.label() + " now"
	pr, err := branchPR(lane.Main, lane.Branch)
	if err != nil {
		fmt.Printf("warning: its pull request was not looked up: %s\n", firstLine(err.Error()))
	} else if pr != nil {
		if linker, ok := tr.(prLinker); !ok {
			said += fmt.Sprintf("; write \"Closes %s\" into PR #%d to link it on GitHub", issue.label(), pr.Number)
		} else if err := linker.linkPR(issue.Ticket, pr.URL, opts["closes"] != ""); err != nil {
			fmt.Printf("warning: PR #%d was not linked: %v\n", pr.Number, err)
		} else {
			said += fmt.Sprintf(", PR #%d linked", pr.Number)
		}
	}
	fmt.Println(said)
	return nil
}

// issueNamed reads the issue a person typed from the repo's tracker.
func issueNamed(arg string, cfg RepoConfig, dir string) (Issue, tracker, error) {
	id := issueID(strings.TrimSpace(arg), cfg)
	if id == "" {
		_, shape := issuePattern(cfg)
		return Issue{}, nil, fail("%q is no issue here: it takes %s", arg, shape)
	}
	tr, err := trackerFor(cfg, dir)
	if err != nil {
		return Issue{}, nil, err
	}
	issue, err := tr.issue(id)
	return issue, tr, err
}

// ticketOfPR links a pull request no lane holds to a ticket.
func ticketOfPR(arg string, opts map[string]string) error {
	repo, err := findRepo(opts["repo"])
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(strings.TrimPrefix(opts["pr"], "#"))
	if err != nil {
		return fail("--pr takes a pull request's number, not %q", opts["pr"])
	}
	cfg := loadRepoConfig(repo.Path, "")
	if cfg.TrackerErr != nil {
		return cfg.TrackerErr
	}
	issue, tr, err := issueNamed(arg, cfg, repo.Path)
	if err != nil {
		return err
	}
	linker, ok := tr.(prLinker)
	if !ok {
		return fail("on GitHub a pull request names its issue itself: write \"Closes %s\" into #%d", issue.label(), number)
	}
	slug := remoteSlug(repo.Path)
	if slug == "" {
		return fail("%s has no GitHub remote", repo.Name)
	}
	if err := linker.linkPR(issue.Ticket, fmt.Sprintf("https://github.com/%s/pull/%d", slug, number), opts["closes"] != ""); err != nil {
		return err
	}
	ticketsChanged()
	fmt.Printf("PR #%d linked to %s\n", number, issue.label())
	return nil
}

// ticketsChanged drops the answers kept on disk and has a running daemon ask again.
func ticketsChanged() {
	_ = os.RemoveAll(laneAnswersDir())
	writeNote("refresh.json", "refresh", toneDim)
	poke()
}
