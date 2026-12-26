package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What is yours stands with the lanes, whether it has one or not: the pull
// requests you opened or are assigned, and the open Linear tickets assigned to
// you. A ticket you only wrote is not: it waits in the backlog. What is left in
// the folded list under the lanes is other people's, and what a robot opens in
// your name.

// yoursIn is an open ticket assigned to you, with the ways a lane of it opens.
type yoursIn struct {
	// Sub is a sub-issue listed for its parent's sake: whoever has it, and
	// finished or not.
	Sub      bool
	Repo     string
	Ticket   kinTicket
	Priority int
	Kin      *ticketKin
	Openings []opening
	Chosen   int
	Usual    string
}

type assignedTicket struct {
	kinTicket
	Priority int
}

const assignedQuery = `query($teams: [String!]) { viewer { assignedIssues(first: 100, filter: {
  team: { key: { in: $teams } }, state: { type: { nin: ["completed", "canceled", "duplicate"] } } }) { nodes { priority ` + linkedFields + ` } } } }`

// linearAssigned are the open tickets assigned to the key's owner, by team:
// what is being worked on first, then by priority.
func linearAssigned(teams []string) map[string][]assignedTicket {
	got, _ := askTracker("assigned", teams, linkedBatch, func(l *linearTracker, part []string, got map[string][]assignedTicket) error {
		var out struct {
			Viewer struct {
				Issues struct {
					Nodes []struct {
						linkedNode
						Priority float64 `json:"priority"`
					} `json:"nodes"`
				} `json:"assignedIssues"`
			} `json:"viewer"`
		}
		if err := l.do(assignedQuery, map[string]any{"teams": part}, &out); err != nil {
			return err
		}
		for _, n := range out.Viewer.Issues.Nodes {
			team, _, _ := strings.Cut(n.Identifier, "-")
			got[team] = append(got[team], assignedTicket{n.kin(), int(n.Priority)})
		}
		for _, list := range got {
			slices.SortStableFunc(list, func(a, b assignedTicket) int {
				return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), cmp.Compare(priorityRank(a.Priority), priorityRank(b.Priority)),
					cmp.Compare(ticketNumber(a.ID), ticketNumber(b.ID)))
			})
		}
		return nil
	})
	return got
}

func stateRank(s ticketState) int {
	return map[string]int{"progress": 0, "review": 0, "todo": 1, "backlog": 2}[s.Kind]
}

// priorityRank puts Linear's "no priority" (0) after its low one (4).
func priorityRank(p int) int {
	if p == 0 {
		return 5
	}
	return p
}

// readYours are your tickets in the Linear repos. Repos that share a team share
// its tickets: the first one lists them.
func readYours(repos []RepoRef, links map[string]linkRepo) []yoursIn {
	var teams []string
	repoOf := map[string]string{}
	for _, r := range repos {
		if team := strings.ToUpper(links[r.Name].team); team != "" && repoOf[team] == "" {
			repoOf[team] = r.Name
			teams = append(teams, team)
		}
	}
	got := linearAssigned(teams)
	var out []yoursIn
	for _, team := range teams {
		for _, t := range got[team] {
			out = append(out, yoursIn{Repo: repoOf[team], Ticket: t.kinTicket, Priority: t.Priority})
		}
	}
	return out
}

// automated says whether a pull request is a release tool's: it is opened with
// a person's token, but nobody wrote it.
func automated(pr *PR) bool {
	return pr.Bot || releaseBranch(pr.Branch)
}

func releaseBranch(branch string) bool {
	return strings.HasPrefix(branch, "release-please--") || strings.HasPrefix(branch, "changeset-release/")
}

// yours tells which rows of a view are yours.
type yours struct {
	me string
	// prs are your pull requests (opened or assigned), tickets the ones assigned
	// to you or in a lane, with the repo's name in front.
	prs     map[string]bool
	tickets map[string]bool
	// placed are the tickets a lane or a pull request above shows already.
	placed map[string]bool
}

func yoursOf(in viewIn) yours {
	y := yours{me: in.Me, prs: map[string]bool{}, tickets: map[string]bool{}, placed: map[string]bool{}}
	for _, m := range in.Mine {
		if m.Repo != "" && m.Why != "review" {
			y.prs[prKey(m.Repo, m.PR)] = true
		}
	}
	for _, t := range in.Yours {
		if !t.Sub {
			y.tickets[t.Ticket.ID] = true
		}
	}
	// What you have a pull request for is yours as well.
	for _, p := range in.PRs {
		if id := p.Linked.id(); id != "" && !automated(p.PR) && (y.me != "" && p.PR.Author == y.me || y.prs[prKey(p.Repo, p.PR)]) {
			y.tickets[id] = true
		}
	}
	for _, l := range in.Lanes {
		if id := linearID(shownTicket(l.View, l.Team)); id != "" && l.View.Managed && !l.View.IsMain {
			y.tickets[id], y.placed[id] = true, true
		}
	}
	for _, p := range in.PRs {
		if id := p.Linked.id(); id != "" && y.has(p) {
			y.placed[id] = true
		}
	}
	return y
}

// subFinished is how many finished sub-issues of one ticket get a row; the
// ticket's count and its menu have them all.
const subFinished = 6

// addSubs lists the sub-issues of every ticket of yours that nothing lists yet,
// so that what a ticket consists of stands under it.
func addSubs(in *viewIn) {
	own := yoursOf(*in)
	has := map[string]bool{}
	for _, t := range in.Yours {
		has[t.Ticket.ID] = true
	}
	for id := range own.placed {
		has[id] = true
	}
	var subs []yoursIn
	add := func(repo string, k *ticketKin) {
		if k == nil || !own.tickets[k.Self.ID] {
			return
		}
		finished := 0
		for _, c := range k.Children {
			if has[c.ID] {
				continue
			}
			if c.over() {
				if finished++; finished > subFinished {
					continue
				}
			}
			has[c.ID] = true
			subs = append(subs, yoursIn{Sub: true, Repo: repo, Ticket: c})
		}
	}
	for _, l := range in.Lanes {
		add(l.View.Repo, l.Kin)
	}
	for _, p := range in.PRs {
		if own.has(p) {
			add(p.Repo, p.Kin)
		}
	}
	for _, t := range in.Yours {
		add(t.Repo, t.Kin)
	}
	var ids []string
	for _, t := range subs {
		ids = append(ids, t.Ticket.ID)
	}
	kin := linearKin("kin-subs", ids)
	for i := range subs {
		if k, ok := kin[subs[i].Ticket.ID]; ok {
			subs[i].Kin = &k
		}
	}
	in.Yours = append(in.Yours, subs...)
}

func prKey(repo string, pr *PR) string { return repo + "#" + strconv.Itoa(pr.Number) }

// has says whether a pull request without a lane stands with the lanes: it is
// yours, or it is for a ticket of yours or a sub-issue of one.
func (y yours) has(p prRow) bool {
	if automated(p.PR) {
		return false
	}
	return y.me != "" && p.PR.Author == y.me || y.prs[prKey(p.Repo, p.PR)] || y.tickets[p.Linked.id()] ||
		p.Kin != nil && p.Kin.Parent != nil && y.tickets[p.Kin.Parent.ID]
}

// linkedPR is a pull request Linear links to a ticket. State is open, draft, merged or closed.
type linkedPR struct {
	Number  int
	Repo    string
	Title   string
	URL     string
	State   string
	Created string
}

func (p linkedPR) pr() *PR {
	state := map[string]string{"merged": "MERGED", "closed": "CLOSED"}[p.State]
	return &PR{Number: p.Number, Title: p.Title, URL: p.URL, State: cmp.Or(state, "OPEN"), Draft: p.State == "draft"}
}

type prAttachment struct {
	Title    string `json:"title"`
	URL      string `json:"url"`
	Metadata struct {
		Number    int    `json:"number"`
		Status    string `json:"status"`
		Branch    string `json:"branch"`
		RepoName  string `json:"repoName"`
		CreatedAt string `json:"createdAt"`
		ClosedAt  string `json:"closedAt"`
		MergedAt  string `json:"mergedAt"`
	} `json:"metadata"`
}

// linkedPRs are the pull requests among a ticket's attachments. A release's is
// left out: it names every ticket it ships.
func linkedPRs(list []prAttachment) []linkedPR {
	var out []linkedPR
	for _, a := range list {
		m := a.Metadata
		if m.Number == 0 || !strings.Contains(a.URL, "/pull/") || releaseBranch(m.Branch) {
			continue
		}
		p := linkedPR{Number: m.Number, Repo: m.RepoName, Title: a.Title, URL: a.URL, State: "open", Created: m.CreatedAt}
		switch {
		case m.Status == "merged" || m.MergedAt != "":
			p.State = "merged"
		case m.Status == "closed" || m.ClosedAt != "":
			p.State = "closed"
		case m.Status == "draft":
			p.State = "draft"
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b linkedPR) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.Number, b.Number))
	})
	return out
}

// ticketStatus is where a ticket without a lane is, by its pull requests and
// sub-issues, and the pull request that says so. finished is set when all of
// them are through and only the ticket is still open: Linear closes it by itself
// only for a pull request that closes it, not for one that contributes.
func ticketStatus(k *ticketKin) (status Cell, pr *linkedPR, finished bool) {
	if k == nil {
		return waitFor("no lane yet"), nil, false
	}
	// The newest of each kind.
	by := map[string]*linkedPR{}
	for i, p := range k.PRs {
		by[p.State] = &k.PRs[i]
	}
	open, done, canceled := 0, 0, 0
	for _, c := range k.Children {
		switch {
		case !c.over():
			open++
		case c.State.Kind == "done":
			done++
		default:
			canceled++
		}
	}
	finish := func(what string) (Cell, bool) {
		// A canceled sub-issue was not done: whether that is fine is the person's to say.
		if canceled > 0 || len(k.openBlockers()) > 0 {
			return waitFor(what + " so far").turn(turnOthers), false
		}
		return Cell{Text: what + " · done?", Tone: toneMagenta, State: "ready", On: turnYou}, true
	}
	if k.Self.over() {
		// The ticket's own state says it all.
		return Cell{Text: "", Tone: toneDim}, cmp.Or(by["merged"], by["closed"]), false
	}
	switch {
	case by["open"] != nil:
		return waitFor("open in " + by["open"].Repo).turn(turnOthers), by["open"], false
	case by["draft"] != nil:
		return waitFor("draft in " + by["draft"].Repo).turn(turnOthers), by["draft"], false
	case open > 0:
		return waitFor(plural(open, "sub-issue open", "sub-issues open")).turn(turnOthers), cmp.Or(by["merged"], by["closed"]), false
	case by["merged"] != nil:
		status, finished = finish("merged")
		return status, by["merged"], finished
	case by["closed"] != nil:
		return waitFor("PR closed, not merged").turn(turnYou), by["closed"], false
	case done > 0 && canceled == 0:
		status, finished = finish("sub-issues done")
		return status, nil, finished
	case k.Self.State.Kind == "progress" || k.Self.State.Kind == "review":
		return waitFor("no pull request yet").turn(turnLane), nil, false
	}
	return waitFor("not started"), nil, false
}

// yoursRow is a ticket of yours without a lane: enter starts one, or opens the
// ticket when only that is left to close.
func yoursRow(t yoursIn, kinds []string) Row {
	r := Row{ID: "ticket:" + t.Repo + "/" + t.Ticket.ID, Kind: "ticket", Cells: map[string]Cell{}, Marks: []Mark{}}
	r.Cells["icon"] = Cell{Text: "a ticket of yours, without a lane", Tone: toneDim, State: "linear"}
	r.Cells["ticket"] = Cell{Text: t.Ticket.ID, Tone: toneFg, State: "linear"}
	r.Cells["title"] = Cell{Text: t.Ticket.Title, Tone: toneFg}
	r.Cells["state"] = ticketStateCell(&t.Ticket.State)
	if t.Sub {
		r.Cells["icon"] = Cell{Text: "a sub-issue, without a lane", Tone: toneDim, State: "linear"}
	}
	over := t.Ticket.over()
	if over {
		r.Cells["ticket"] = Cell{Text: t.Ticket.ID, Tone: toneDim, State: "linear"}
		r.Cells["title"] = Cell{Text: t.Ticket.Title, Tone: toneDim}
	}
	status, pr, finished := ticketStatus(t.Kin)
	r.Cells["status"] = status
	r.Actions = []Action{{ID: "issue", Key: "l", Label: ticketLabel("linear"), Detail: "open " + t.Ticket.ID, Enabled: true, Args: []string{"open", "--url", t.Ticket.URL}}}
	if pr != nil {
		c := prWord(pr.pr())
		if more := len(t.Kin.PRs) - 1; more > 0 {
			c.Text += fmt.Sprintf(" +%d", more)
		}
		r.Cells["pr"] = c
		r.Actions = append(r.Actions, Action{ID: "github", Key: "o", Label: "PR on GitHub", Detail: fmt.Sprintf("open #%d on GitHub", pr.Number), Enabled: true,
			Args: []string{"open", "--url", pr.URL}})
	}
	linkCells(r, map[string]string{"ticket": "issue", "pr": "github"})
	usual := cmp.Or(t.Usual, kindClaude)
	menu := &Menu{Title: t.Ticket.ID, Lines: []string{t.Ticket.Title}, Kinds: kinds, Usual: usual}
	if menu.Kinds == nil {
		menu.Kinds = []string{}
	}
	chosen := t.Chosen
	if finished || over {
		chosen = -1
	}
	if !over {
		menu.Actions = openingActions(t.Openings, chosen, usual, kinds)
	}
	menu.Actions = append(menu.Actions, r.Actions...)
	if finished || over {
		menu.Actions[len(menu.Actions)-len(r.Actions)].Default = true
	}
	r.Menu = menu
	return r
}
